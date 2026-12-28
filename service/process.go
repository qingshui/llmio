package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"llmio/models"
)

const (
	InitScannerBufferSize = 1024 * 8         // 8KB
	MaxScannerBufferSize  = 1024 * 1024 * 64 // 64MB
)

type Processer func(ctx context.Context, pr io.Reader, stream bool, start time.Time) (*models.ChatLog, *models.OutputUnion, error)

func ProcesserOpenAI(ctx context.Context, pr io.Reader, stream bool, start time.Time) (*models.ChatLog, *models.OutputUnion, error) {
	// 首字时延
	var firstChunkTime time.Duration
	var once sync.Once

	var usageStr string
	var output models.OutputUnion
	var size int

	scanner := bufio.NewScanner(pr)
	scanner.Buffer(make([]byte, 0, InitScannerBufferSize), MaxScannerBufferSize)
	for chunk, chunkSize := range ScannerToken(scanner) {
		size += chunkSize
		once.Do(func() {
			firstChunkTime = time.Since(start)
		})
		if !stream {
			output.OfString = chunk
			usageStr = gjson.Get(chunk, "usage").String()
			break
		}
		chunk = strings.TrimPrefix(chunk, "data: ")
		if chunk == "[DONE]" {
			break
		}
		// 流式过程中错误
		errStr := gjson.Get(chunk, "error")
		if errStr.Exists() {
			return nil, nil, errors.New(errStr.String())
		}
		output.OfStringArray = append(output.OfStringArray, chunk)

		// 部分厂商openai格式中 每段sse响应都会返回usage 兼容性考虑
		// if usageStr != "" {
		// 	break
		// }

		usage := gjson.Get(chunk, "usage")
		if usage.Exists() && usage.Get("total_tokens").Int() != 0 {
			usageStr = usage.String()
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, err
	}

	// token用量
	var openaiUsage models.Usage
	usage := []byte(usageStr)
	if json.Valid(usage) {
		if err := json.Unmarshal(usage, &openaiUsage); err != nil {
			return nil, nil, err
		}
	}

	chunkTime := time.Since(start) - firstChunkTime

	return &models.ChatLog{
		FirstChunkTime: firstChunkTime,
		ChunkTime:      chunkTime,
		Usage:          openaiUsage,
		Tps:            float64(openaiUsage.CompletionTokens) / time.Since(start).Seconds(),
		Size:           size,
	}, &output, nil
}

type OpenAIResUsage struct {
	InputTokens        int64              `json:"input_tokens"`
	OutputTokens       int64              `json:"output_tokens"`
	TotalTokens        int64              `json:"total_tokens"`
	InputTokensDetails InputTokensDetails `json:"input_tokens_details"`
}

type InputTokensDetails struct {
	CachedTokens int64 `json:"cached_tokens"`
}

type AnthropicUsage struct {
	InputTokens              int64  `json:"input_tokens"`
	CacheCreationInputTokens int64  `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64  `json:"cache_read_input_tokens"`
	OutputTokens             int64  `json:"output_tokens"`
	ServiceTier              string `json:"service_tier"`
}

func ProcesserOpenAiRes(ctx context.Context, pr io.Reader, stream bool, start time.Time) (*models.ChatLog, *models.OutputUnion, error) {
	// 首字时延
	var firstChunkTime time.Duration
	var once sync.Once

	var usageStr string
	var output models.OutputUnion
	var size int

	scanner := bufio.NewScanner(pr)
	scanner.Buffer(make([]byte, 0, InitScannerBufferSize), MaxScannerBufferSize)
	var event string
	for chunk, chunkSize := range ScannerToken(scanner) {
		size += chunkSize
		once.Do(func() {
			firstChunkTime = time.Since(start)
		})
		if !stream {
			output.OfString = chunk
			usageStr = gjson.Get(chunk, "usage").String()
			break
		}

		if after, ok := strings.CutPrefix(chunk, "event: "); ok {
			event = after
			continue
		}
		content := strings.TrimPrefix(chunk, "data: ")
		if content == "" {
			continue
		}
		output.OfStringArray = append(output.OfStringArray, content)
		if event == "response.completed" {
			usageStr = gjson.Get(content, "response.usage").String()
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, err
	}

	var openAIResUsage OpenAIResUsage
	usage := []byte(usageStr)
	if json.Valid(usage) {
		if err := json.Unmarshal(usage, &openAIResUsage); err != nil {
			return nil, nil, err
		}
	}

	chunkTime := time.Since(start) - firstChunkTime

	return &models.ChatLog{
		FirstChunkTime: firstChunkTime,
		ChunkTime:      chunkTime,
		Usage: models.Usage{
			PromptTokens:     openAIResUsage.InputTokens,
			CompletionTokens: openAIResUsage.OutputTokens,
			TotalTokens:      openAIResUsage.TotalTokens,
			PromptTokensDetails: models.PromptTokensDetails{
				CachedTokens: openAIResUsage.InputTokensDetails.CachedTokens,
			},
		},
		Tps:  float64(openAIResUsage.OutputTokens) / time.Since(start).Seconds(),
		Size: size,
	}, &output, nil
}

func ProcesserAnthropic(ctx context.Context, pr io.Reader, stream bool, start time.Time) (*models.ChatLog, *models.OutputUnion, error) {
	// 首字时延
	var firstChunkTime time.Duration
	var once sync.Once

	var usageStr string
	// 流式下 Anthropic 的 input_tokens 只在 message_start 出现，
	// output_tokens 只在 message_delta 出现，需分别记录后合并。
	var startUsageStr string
	var deltaUsageStr string

	var output models.OutputUnion
	var size int

	scanner := bufio.NewScanner(pr)
	scanner.Buffer(make([]byte, 0, InitScannerBufferSize), MaxScannerBufferSize)
	var event string
	// 流式响应必须以 message_stop 结束；缺失说明上游流被中途掐断
	// （例如代理层淘汰慢消费者），需按失败记录，不能默默记成 success + 0 tokens。
	var sawMessageStop bool
	var streamErr error
	for scanner.Scan() {
		chunk := scanner.Text()
		if chunk == "" {
			// SSE 空行标志一个事件结束，重置 event 避免跨事件串台
			event = ""
			continue
		}
		size += len(scanner.Bytes())
		once.Do(func() {
			firstChunkTime = time.Since(start)
		})
		if !stream {
			output.OfString = chunk
			usageStr = gjson.Get(chunk, "usage").String()
			break
		}
		if strings.HasPrefix(chunk, ":") {
			continue
		}

		// SSE 规范中冒号后的单个空格可选，同时兼容尾随空白
		if after, ok := strings.CutPrefix(chunk, "event:"); ok {
			event = strings.TrimSpace(after)
			continue
		}

		after, ok := strings.CutPrefix(chunk, "data:")
		if !ok {
			continue
		}
		after = strings.TrimPrefix(after, " ")
		if after == "" {
			continue
		}

		output.OfStringArray = append(output.OfStringArray, after)
		evType := event
		if evType == "" {
			evType = gjson.Get(after, "type").String()
		}
		switch evType {
		case "message_start":
			// message_start 的 usage 在 message.usage 里，含 input_tokens
			startUsageStr = gjson.Get(after, "message.usage").String()
		case "message_delta":
			deltaUsageStr = gjson.Get(after, "usage").String()
		case "message_stop":
			sawMessageStop = true
		case "error":
			// 记录错误但继续读至 EOF，避免提前关闭 io.Pipe 截断发给客户端的响应，
			// 并保留已统计的 size/usage 指标。
			errDetail := gjson.Get(after, "error").String()
			if errDetail == "" {
				errDetail = after
			}
			if streamErr == nil {
				streamErr = fmt.Errorf("anthropic stream error: %s", errDetail)
			}
		}
	}

	// 合并 message_start 与 message_delta 的 usage：input 来自前者，output 来自后者
	if stream {
		var startU, deltaU AnthropicUsage
		if json.Valid([]byte(startUsageStr)) {
			_ = json.Unmarshal([]byte(startUsageStr), &startU)
		}
		if json.Valid([]byte(deltaUsageStr)) {
			_ = json.Unmarshal([]byte(deltaUsageStr), &deltaU)
		}
		merged, _ := json.Marshal(AnthropicUsage{
			InputTokens:              startU.InputTokens,
			CacheCreationInputTokens: startU.CacheCreationInputTokens,
			CacheReadInputTokens:     startU.CacheReadInputTokens,
			OutputTokens:             deltaU.OutputTokens,
			ServiceTier:              deltaU.ServiceTier,
		})
		usageStr = string(merged)
	}

	var anthropicUsage AnthropicUsage
	usage := []byte(usageStr)
	if json.Valid(usage) {
		if err := json.Unmarshal(usage, &anthropicUsage); err != nil {
			return nil, &output, err
		}
	}

	chunkTime := time.Since(start) - firstChunkTime
	var tps float64
	if elapsed := time.Since(start).Seconds(); elapsed > 0 {
		tps = float64(anthropicUsage.OutputTokens) / elapsed
	}
	chatLog := &models.ChatLog{
		FirstChunkTime: firstChunkTime,
		ChunkTime:      chunkTime,
		Usage: models.Usage{
			PromptTokens:     anthropicUsage.InputTokens + anthropicUsage.CacheReadInputTokens,
			CompletionTokens: anthropicUsage.OutputTokens,
			TotalTokens:      anthropicUsage.InputTokens + anthropicUsage.CacheReadInputTokens + anthropicUsage.OutputTokens,
			PromptTokensDetails: models.PromptTokensDetails{
				CachedTokens: anthropicUsage.CacheReadInputTokens,
			},
		},
		Tps:  tps,
		Size: size,
	}

	if err := scanner.Err(); err != nil {
		return chatLog, &output, err
	}
	if streamErr != nil {
		return chatLog, &output, streamErr
	}
	if stream && !sawMessageStop {
		return chatLog, &output, errors.New("anthropic stream ended before message_stop (incomplete response)")
	}
	return chatLog, &output, nil
}

func ProcesserGemini(ctx context.Context, pr io.Reader, stream bool, start time.Time) (*models.ChatLog, *models.OutputUnion, error) {
	// 首字时延
	var firstChunkTime time.Duration
	var once sync.Once

	var usageStr string
	var output models.OutputUnion
	var size int

	if !stream {
		bodyBytes, err := io.ReadAll(pr)
		if err != nil {
			return nil, nil, err
		}
		size += len(bodyBytes)
		once.Do(func() {
			firstChunkTime = time.Since(start)
		})
		output.OfString = string(bodyBytes)

		usageStr = gjson.GetBytes(bodyBytes, "usageMetadata").String()

	} else {
		scanner := bufio.NewScanner(pr)
		scanner.Buffer(make([]byte, 0, InitScannerBufferSize), MaxScannerBufferSize)
		for chunk, chunkSize := range ScannerToken(scanner) {
			size += chunkSize
			once.Do(func() {
				firstChunkTime = time.Since(start)
			})

			if strings.HasPrefix(chunk, "event:") {
				continue
			}

			payload := ""
			if after, ok := strings.CutPrefix(chunk, "data: "); ok {
				payload = after
			} else if strings.HasPrefix(chunk, "{") || strings.HasPrefix(chunk, "[") {
				payload = chunk
			} else {
				continue
			}
			if payload == "" {
				continue
			}
			if payload == "[DONE]" {
				break
			}

			// 流式过程中错误
			errStr := gjson.Get(payload, "error")
			if errStr.Exists() {
				return nil, nil, errors.New(errStr.String())
			}

			output.OfStringArray = append(output.OfStringArray, payload)
			usageMetadata := gjson.Get(payload, "usageMetadata")
			if usageMetadata.Exists() && usageMetadata.Get("totalTokenCount").Int() != 0 {
				usageStr = usageMetadata.String()
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, nil, err
		}
	}

	var usage models.Usage
	usageMetadata := gjson.Parse(usageStr)
	if usageMetadata.Exists() {
		usage.PromptTokens = usageMetadata.Get("promptTokenCount").Int()
		usage.CompletionTokens = usageMetadata.Get("candidatesTokenCount").Int() + usageMetadata.Get("thoughtsTokenCount").Int()
		usage.TotalTokens = usageMetadata.Get("totalTokenCount").Int()
		if usage.TotalTokens == 0 {
			usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		}
	}

	chunkTime := time.Since(start) - firstChunkTime

	return &models.ChatLog{
		FirstChunkTime: firstChunkTime,
		ChunkTime:      chunkTime,
		Usage:          usage,
		Tps:            float64(usage.CompletionTokens) / time.Since(start).Seconds(),
		Size:           size,
	}, &output, nil
}

func ScannerToken(reader *bufio.Scanner) iter.Seq2[string, int] {
	return func(yield func(string, int) bool) {
		for reader.Scan() {
			chunk := reader.Text()
			if chunk == "" {
				continue
			}
			if !yield(chunk, len(reader.Bytes())) {
				return
			}
		}
	}
}
