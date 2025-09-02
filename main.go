package main

import (
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/CyCoreSystems/audiosocket"
)

// 設定定数
const (
	AudioSocketPort = "9092"
	AudioSocketHost = "127.0.0.1"
	AudioFrameSize  = 320 // 20ms at 8kHz, 16-bit mono
	BufferSize      = 160000 // 10s buffer
)

// Server は AudioSocket サーバーを管理
type Server struct {
	listener net.Listener
	wg       sync.WaitGroup
	shutdown chan struct{}
}

// NewServer は新しいサーバーインスタンスを作成
func NewServer() *Server {
	return &Server{
		shutdown: make(chan struct{}),
	}
}

// Start はサーバーを開始
func (s *Server) Start() error {
	addr := fmt.Sprintf("%s:%s", AudioSocketHost, AudioSocketPort)
	
	var err error
	s.listener, err = net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	
	log.Printf("AudioSocket server started on %s", addr)
	
	// 接続受け入れループ
	go func() {
		for {
			conn, err := s.listener.Accept()
			if err != nil {
				select {
				case <-s.shutdown:
					return
				default:
					log.Printf("Failed to accept connection: %v", err)
					continue
				}
			}
			
			log.Printf("New AudioSocket connection from %s", conn.RemoteAddr())
			
			// 各接続を別 goroutine で処理
			s.wg.Add(1)
			go s.handleConnection(conn)
		}
	}()
	
	return nil
}

// Stop はサーバーを停止
func (s *Server) Stop() error {
	close(s.shutdown)
	
	if s.listener != nil {
		s.listener.Close()
	}
	
	// 全ての接続処理の完了を待機
	s.wg.Wait()
	
	log.Printf("AudioSocket server stopped")
	return nil
}

// handleConnection は個別の AudioSocket 接続を処理
func (s *Server) handleConnection(conn net.Conn) {
	defer s.wg.Done()
	defer conn.Close()
	
	// AudioSocket 接続 ID を取得
	id, err := audiosocket.GetID(conn)
	if err != nil {
		log.Printf("Failed to get AudioSocket ID: %v", err)
		return
	}
	
	log.Printf("AudioSocket connection ID: %s", id)
	
	// OpenAI クライアントを作成
	openaiClient := NewOpenAIClient()
	defer openaiClient.Close()
	
	// OpenAI に接続
	if err := openaiClient.Connect(); err != nil {
		log.Printf("Failed to connect to OpenAI: %v", err)
		return
	}
	
	// 音声バッファを作成
	audioBuffer := make([]byte, 0, BufferSize)
	
	// 双方向通信を開始
	s.handleCommunication(conn, openaiClient, &audioBuffer)
	
	log.Printf("AudioSocket connection closed from %s", conn.RemoteAddr())
}

// handleCommunication は AudioSocket と OpenAI 間の双方向通信を処理
func (s *Server) handleCommunication(conn net.Conn, openaiClient *OpenAIClient, audioBuffer *[]byte) {
	// AudioSocket 読み取り用チャネル
	audioFromSocket := make(chan []byte, 10)
	
	// AudioSocket 読み取り goroutine
	go s.audioReadLoop(conn, audioFromSocket)
	
	// 20ms 間隔のタイマー
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	
	for {
		select {
		case <-s.shutdown:
			log.Printf("Server shutdown requested")
			return
			
		case <-ticker.C:
			// 20ms 間隔で AudioSocket に音声を送信
			outputData := make([]byte, AudioFrameSize)
			if len(*audioBuffer) >= AudioFrameSize {
				// バッファに十分なデータがある場合
				copy(outputData, (*audioBuffer)[:AudioFrameSize])
				*audioBuffer = (*audioBuffer)[AudioFrameSize:]
			} else if len(*audioBuffer) > 0 {
				// バッファが不足している場合、残りのデータをコピーし、不足分は無音（0）で埋める
				copy(outputData, *audioBuffer)
				*audioBuffer = (*audioBuffer)[:0] // バッファをクリア
			}
			// len(*audioBuffer) == 0 の場合は outputData は無音のまま
			
			msg := audiosocket.SlinMessage(outputData)
			if _, err := conn.Write(msg); err != nil {
				log.Printf("Failed to write to AudioSocket: %v", err)
				return
			}
			
		case audioData, ok := <-audioFromSocket:
			if !ok {
				log.Printf("AudioSocket read loop terminated")
				return
			}
			// AudioSocket → OpenAI 送信
			openaiClient.SendAudio(audioData)
			
		case aiData, ok := <-openaiClient.ReceiveAudio():
			if !ok {
				log.Printf("OpenAI connection lost")
				return
			}
			// OpenAI → AudioBuffer 追加
			*audioBuffer = append(*audioBuffer, aiData...)
		}
	}
}

// audioReadLoop は AudioSocket から音声データを読み取り
func (s *Server) audioReadLoop(conn net.Conn, audioFromSocket chan<- []byte) {
	defer close(audioFromSocket)
	
	for {
		select {
		case <-s.shutdown:
			return
		default:
			// AudioSocket メッセージを読み取り
			msg, err := audiosocket.NextMessage(conn)
			if err != nil {
				log.Printf("Failed to read AudioSocket message: %v", err)
				return
			}
			
			// メッセージタイプに基づいて処理
			switch msg.Kind() {
			case audiosocket.KindSlin:
				// 音声データの場合、チャネルに送信
				audioFromSocket <- msg.Payload()
				
			case audiosocket.KindHangup:
				// 切断メッセージの場合、ログを出力して終了
				log.Printf("Received hangup message")
				return
				
			case audiosocket.KindDTMF:
				// DTMF メッセージの場合、ログを出力
				log.Printf("Received DTMF: %s", string(msg.Payload()))
				
			case audiosocket.KindError:
				// エラーメッセージの場合、ログを出力
				log.Printf("Received error message: %s", string(msg.Payload()))
				
			default:
				// 未知のメッセージタイプの場合、ログを出力
				log.Printf("Unknown message type: %d", msg.Kind())
			}
		}
	}
}

func main() {
	// OpenAI API キーの確認
	if os.Getenv("OPENAI_API_KEY") == "" {
		log.Fatal("OPENAI_API_KEY environment variable is required")
	}
	
	log.Printf("asterisk-openai-realtime-bridge starting up")
	
	// サーバーを作成
	server := NewServer()
	
	// サーバーを開始
	if err := server.Start(); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
	
	// シグナルハンドリング
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	
	// シャットダウンシグナルを待機
	sig := <-sigCh
	log.Printf("Received signal %v, shutting down gracefully", sig)
	
	// サーバーを停止
	if err := server.Stop(); err != nil {
		log.Printf("Error during server shutdown: %v", err)
	}
	
	log.Printf("asterisk-openai-realtime-bridge shutdown complete")
}
