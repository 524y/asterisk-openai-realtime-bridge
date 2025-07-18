# Asterisk OpenAI Realtime Bridge

Asterisk の AudioSocket プロトコルと OpenAI Realtime API を接続するシンプルな PoC 用ブリッジです。

## 概要

このプログラムは、Asterisk から受信した音声を OpenAI Realtime API に送信し、AI からの応答音声を Asterisk に返す PoC 用のリアルタイム音声ブリッジです。

## システム要件

- Go 1.21 以上
- OpenAI API キー
- Asterisk（AudioSocket モジュール有効）

## インストール

```bash
# 依存関係をインストール
go mod tidy

# ビルド
go build
```

## 使用方法

### 1. 環境変数設定

```bash
export OPENAI_API_KEY="your-openai-api-key"
```

### 2. プログラム実行

```bash
./asterisk-openai-realtime-bridge
```

9092 ポートで AudioSocket 接続を待機します。

### 3. Asterisk 設定例

```ini
; extensions.conf
[default]
exten => 9092,1,Answer()
same  => n,AudioSocket(40325ec2-5efd-4bd3-805f-53576e581d13,localhost:9092)
same  => n,Hangup()
```

## 設定

以下の設定がハードコーディングされています：

- **AudioSocket ポート**: 9092
- **音声フレームサイズ**: 320 バイト（20ms）
- **音声バッファサイズ**: 160000 バイト（10s）
- **OpenAI モデル**: gpt-4o-mini-realtime-preview-2024-12-17
- **AI 音声**: alloy
- **システムプロンプト**: あなたは親切なAIアシスタントです。簡潔で丁寧な言葉で応答してください。

## 音声処理フロー

```
[Asterisk] ---(signed linear 16-bit PCM)--- [Bridge] ---(G.711 μ-law)--- [OpenAI]
```

### 詳細処理フロー

1. **Asterisk → OpenAI**:
   - Asterisk からの音声をコーデック変換し、OpenAI に送信

2. **OpenAI → Asterisk**:
   - OpenAI からの音声をコーデック変換し、バッファに蓄積
   - 20ms ごとにバッファから取り出し、Asterisk に送信

## ログ出力

以下の情報をログとして出力します：

- 接続状態（AudioSocket、OpenAI）
- 音声転写結果（ユーザー発話、AI 発話）
- エラー情報

## 終了方法

`Ctrl+C` または `SIGTERM` シグナルでプログラムを終了できます。

## 免責事項

このソフトウェアは PoC として提供されており、作者は使用によって生じた損害について責任を負いません。

## ライセンス

このプロジェクトは MIT ライセンスの下で公開されています。詳細は [LICENSE](LICENSE) ファイルを参照してください。
