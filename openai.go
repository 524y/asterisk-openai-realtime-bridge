package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"sync"

	"github.com/gorilla/websocket"
	"github.com/zaf/g711"
)

// OpenAI Realtime API 設定
const (
	OpenAIModel        = "gpt-realtime"
	OpenAIVoice        = "alloy"
	OpenAIWebSocketURL = "wss://api.openai.com/v1/realtime"
	OpenAISystemPrompt = "あなたは親切なAIアシスタントです。簡潔で丁寧な言葉で応答してください。"
)

// OpenAIClient は OpenAI Realtime API との WebSocket 接続を管理
type OpenAIClient struct {
	conn          *websocket.Conn
	sendChannel   chan []byte
	receiveChannel chan []byte
	shutdown      chan struct{}
	wg            sync.WaitGroup
}

// NewOpenAIClient は新しい OpenAI クライアントを作成
func NewOpenAIClient() *OpenAIClient {
	return &OpenAIClient{
		sendChannel:   make(chan []byte, 10),
		receiveChannel: make(chan []byte, 10),
		shutdown:      make(chan struct{}),
	}
}

// Connect は OpenAI Realtime API への WebSocket 接続を確立
func (c *OpenAIClient) Connect() error {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("OPENAI_API_KEY environment variable is required")
	}
	
	// WebSocket 接続用 URL 構築
	u, err := url.Parse(OpenAIWebSocketURL)
	if err != nil {
		return fmt.Errorf("failed to parse WebSocket URL: %w", err)
	}
	
	// クエリパラメータを設定
	q := u.Query()
	q.Set("model", OpenAIModel)
	u.RawQuery = q.Encode()
	
	// WebSocket 接続ヘッダーを設定
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+apiKey)
	
	// WebSocket 接続を確立
	c.conn, _, err = websocket.DefaultDialer.Dial(u.String(), headers)
	if err != nil {
		return fmt.Errorf("failed to connect to OpenAI WebSocket: %w", err)
	}
	
	log.Printf("Connected to OpenAI Realtime API")
	
	// セッション設定を送信
	if err := c.configureSession(); err != nil {
		c.conn.Close()
		return fmt.Errorf("failed to configure session: %w", err)
	}
	
	// 通信処理を開始
	c.startCommunication()
	
	return nil
}

// Close は OpenAI クライアント接続を閉じる
func (c *OpenAIClient) Close() error {
	close(c.shutdown)
	
	if c.conn != nil {
		c.conn.Close()
	}
	
	// 全ての処理完了を待機
	c.wg.Wait()
	
	close(c.sendChannel)
	close(c.receiveChannel)
	
	log.Printf("OpenAI client connection closed")
	return nil
}

// SendAudio は音声データを送信用チャネルに送信
func (c *OpenAIClient) SendAudio(audioData []byte) {
	select {
	case c.sendChannel <- audioData:
	case <-c.shutdown:
	}
}

// ReceiveAudio は音声データ受信用チャネルを返す
func (c *OpenAIClient) ReceiveAudio() <-chan []byte {
	return c.receiveChannel
}

// configureSession は OpenAI Realtime セッションを設定
func (c *OpenAIClient) configureSession() error {
	sessionConfig := map[string]interface{}{
		"type": "session.update",
		"session": map[string]interface{}{
			"type": "realtime",
			"audio": map[string]interface{}{
				"input": map[string]interface{}{
					"format": map[string]interface{}{
						"type": "audio/pcmu",
					},
					"transcription": map[string]interface{}{
						"model": "gpt-4o-mini-transcribe",
					},
				},
				"output": map[string]interface{}{
					"format": map[string]interface{}{
						"type": "audio/pcmu",
					},
					"voice":  OpenAIVoice,
				},
			},
			"instructions": OpenAISystemPrompt,
		},
	}
	
	return c.conn.WriteJSON(sessionConfig)
}

// startCommunication は通信用 goroutine を開始
func (c *OpenAIClient) startCommunication() {
	// WebSocket 読み取り用チャネル
	wsMessageCh := make(chan map[string]interface{}, 10)
	
	// WebSocket 読み取り goroutine
	c.wg.Add(1)
	go c.wsReadLoop(wsMessageCh)
	
	// 通信ループ
	c.wg.Add(1)
	go c.handleCommunication(wsMessageCh)
}

// wsReadLoop は WebSocket からメッセージを読み取り
func (c *OpenAIClient) wsReadLoop(wsMessageCh chan<- map[string]interface{}) {
	defer c.wg.Done()
	defer close(wsMessageCh)
	
	for {
		select {
		case <-c.shutdown:
			return
		default:
			var message map[string]interface{}
			if err := c.conn.ReadJSON(&message); err != nil {
				log.Printf("OpenAI WebSocket read ended: %v", err)
				return
			}
			wsMessageCh <- message
		}
	}
}

// handleCommunication は OpenAI との双方向通信を処理
func (c *OpenAIClient) handleCommunication(wsMessageCh <-chan map[string]interface{}) {
	defer c.wg.Done()
	
	for {
		select {
		case <-c.shutdown:
			return
			
		case audioData := <-c.sendChannel:
			// PCM 16-bit から G.711 u-law に変換
			ulawData := g711.EncodeUlaw(audioData)
			
			// Base64 エンコード
			encodedAudio := base64.StdEncoding.EncodeToString(ulawData)
			
			// OpenAI API に送信するイベント
			event := map[string]interface{}{
				"type":  "input_audio_buffer.append",
				"audio": encodedAudio,
			}
			
			if err := c.conn.WriteJSON(event); err != nil {
				log.Printf("Failed to send audio to OpenAI: %v", err)
				return
			}
			
		case message := <-wsMessageCh:
			// WebSocket からの受信メッセージを処理
			c.handleMessage(message)
		}
	}
}

// handleMessage は OpenAI からの各種メッセージを処理
func (c *OpenAIClient) handleMessage(message map[string]interface{}) {
	msgType, ok := message["type"].(string)
	if !ok {
		return
	}
	
	switch msgType {
	case "session.created":
		log.Printf("OpenAI session created")
		
	case "session.updated":
		log.Printf("OpenAI session updated")
		
	case "response.output_audio.delta":
		// 音声データを受信
		if audioB64, ok := message["delta"].(string); ok {
			c.handleAudioDelta(audioB64)
		}
		
	case "conversation.item.input_audio_transcription.completed":
		// ユーザー音声転写を受信
		if transcript, ok := message["transcript"].(string); ok && transcript != "" {
			log.Printf("User: %s", transcript)
		}
		
	case "response.output_audio_transcript.done":
		// AI 音声転写を受信
		if transcript, ok := message["transcript"].(string); ok && transcript != "" {
			log.Printf("AI: %s", transcript)
		}
		
	case
		"input_audio_buffer.speech_started",
		"input_audio_buffer.speech_stopped",
		"input_audio_buffer.committed",
		"conversation.item.added",
		"conversation.item.done",
		"response.created",
		"response.output_item.added",
		"response.content_part.added",
		"response.output_audio.done",
		"response.content_part.done",
		"response.output_item.done",
		"response.done",
		"rate_limits.updated":
		log.Printf("%s", msgType)
		
	case "conversation.item.input_audio_transcription.delta":
	case "response.output_audio_transcript.delta":
		
	default:
		// その他のメッセージはデバッグ用にログ出力
		if msg, err := json.Marshal(message); err == nil {
			log.Printf("Received OpenAI message type: %s: %s", msgType, string(msg))
		}
	}
}

// handleAudioDelta は OpenAI からの音声デルタを処理
func (c *OpenAIClient) handleAudioDelta(audioB64 string) {
	// Base64 デコード
	ulawData, err := base64.StdEncoding.DecodeString(audioB64)
	if err != nil {
		log.Printf("Failed to decode audio data: %v", err)
		return
	}
	
	// G.711 u-law から PCM 16-bit に変換
	pcmData := g711.DecodeUlaw(ulawData)
	
	// 受信チャネルに送信
	select {
	case c.receiveChannel <- pcmData:
	case <-c.shutdown:
	}
}
