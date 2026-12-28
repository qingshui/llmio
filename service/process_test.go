package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"llmio/consts"
	"llmio/models"
)

const anthropicCompleteStream = `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":5}}}

event: content_block_delta
data: {"type":"content_block_delta","delta":{"text":"hi"}}

event: message_delta
data: {"type":"message_delta","usage":{"output_tokens":7}}

event: message_stop
data: {"type":"message_stop"}

`

// 完整流：正常记录 usage 与输出，不报错。
func TestProcesserAnthropicCompleteStream(t *testing.T) {
	log, out, err := ProcesserAnthropic(context.Background(), strings.NewReader(anthropicCompleteStream), true, time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if log.Usage.PromptTokens != 15 || log.Usage.CompletionTokens != 7 {
		t.Fatalf("usage = %+v, want prompt 15 / completion 7", log.Usage)
	}
	if out == nil || len(out.OfStringArray) != 4 {
		t.Fatalf("output = %+v, want 4 data payloads", out)
	}
}

// 没有 message_stop 的截断流（如代理中途淘汰）必须报错，但仍保留已采集的 prompt_tokens 与 size。
func TestProcesserAnthropicTruncatedStream(t *testing.T) {
	truncated := strings.Split(anthropicCompleteStream, "event: message_stop")[0]
	log, out, err := ProcesserAnthropic(context.Background(), strings.NewReader(truncated), true, time.Now())
	if err == nil {
		t.Fatal("expected error for stream without message_stop")
	}
	if !strings.Contains(err.Error(), "message_stop") {
		t.Fatalf("error = %v, want mention of message_stop", err)
	}
	if log == nil || log.Usage.PromptTokens != 15 || log.Size == 0 {
		t.Fatalf("expected partial metrics preserved on truncation, got %+v", log)
	}
	if out == nil || len(out.OfStringArray) != 3 {
		t.Fatalf("expected partial output preserved, got %+v", out)
	}
}

// 上游 SSE error 事件必须报错，且继续消费完整个流不提前中断管道。
func TestProcesserAnthropicErrorEvent(t *testing.T) {
	body := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":12}}}\n\n" +
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"relay stream evicted: consumer backlog full\"}}\n\n"
	log, _, err := ProcesserAnthropic(context.Background(), strings.NewReader(body), true, time.Now())
	if err == nil {
		t.Fatal("expected error for anthropic error event")
	}
	if !strings.Contains(err.Error(), "evicted") {
		t.Fatalf("error = %v, want underlying error message", err)
	}
	if log == nil || log.Usage.PromptTokens != 12 {
		t.Fatalf("expected prompt_tokens=12 preserved on error event, got %+v", log)
	}
}

// 兼容 SSE 冒号后无空格、缺少 event: 头以及空行重置 event。
func TestProcesserAnthropicFlexibleSSEParsing(t *testing.T) {
	body := strings.Join([]string{
		": keep-alive",
		"event:message_start",
		`data:{"type":"message_start","message":{"usage":{"input_tokens":8}}}`,
		"",
		`data: {"type":"message_delta","usage":{"output_tokens":4}}`,
		"",
		`data:{"type":"message_stop"}`,
		"",
	}, "\n")
	log, out, err := ProcesserAnthropic(context.Background(), strings.NewReader(body), true, time.Now())
	if err != nil {
		t.Fatalf("unexpected error on spec-compliant SSE without spaces/event headers: %v", err)
	}
	if log.Usage.PromptTokens != 8 || log.Usage.CompletionTokens != 4 {
		t.Fatalf("usage = %+v, want 8/4", log.Usage)
	}
	if out == nil || len(out.OfStringArray) != 3 {
		t.Fatalf("output = %+v, want 3 items", out)
	}
}

// 无 event: 头时，data 内的 type=error 也必须被识别为错误。
func TestProcesserAnthropicDataOnlyErrorEvent(t *testing.T) {
	body := `data:{"type":"error","error":{"type":"api_error","message":"upstream dropped"}}` + "\n\n"
	_, _, err := ProcesserAnthropic(context.Background(), strings.NewReader(body), true, time.Now())
	if err == nil || !strings.Contains(err.Error(), "upstream dropped") {
		t.Fatalf("expected error from data-only error event, got %v", err)
	}
}

// RecordLog 真实调用验证：
// 1. 即使 processer 提前返回错误，RecordLog 必须排空 io.Pipe，绝不让主协程 io.Copy 收到 ErrClosedPipe；
// 2. ProcesserAnthropic 遇到 error 事件时，RecordLog 把 status=error 与已采集的 prompt_tokens/size 写入 DB。
func TestRecordLogDrainsPipeOnEarlyProcesserError(t *testing.T) {
	setupRoutingDB(t)
	ctx := context.Background()

	logID, err := SaveChatLog(ctx, models.ChatLog{
		Name:   "test-model",
		Status: consts.StatusRunning,
		Style:  consts.StyleAnthropic,
	})
	if err != nil {
		t.Fatalf("SaveChatLog: %v", err)
	}

	pr, pw := io.Pipe()
	payload := "event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"boom\"}}\n\n" + strings.Repeat("trailing-bytes\n", 1024)
	tee := io.TeeReader(strings.NewReader(payload), pw)

	earlyErrProc := func(ctx context.Context, r io.Reader, stream bool, start time.Time) (*models.ChatLog, *models.OutputUnion, error) {
		buf := make([]byte, 32)
		_, _ = r.Read(buf)
		return nil, nil, errors.New("early error")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		RecordLog(ctx, time.Now(), pr, earlyErrProc, logID, Before{Stream: true}, false, false)
	}()

	var dst bytes.Buffer
	if _, err := io.Copy(&dst, tee); err != nil {
		t.Fatalf("io.Copy failed due to closed pipe: %v", err)
	}
	_ = pw.Close()
	<-done
	if dst.String() != payload {
		t.Fatalf("copied %d bytes, want %d bytes", dst.Len(), len(payload))
	}

	// Verify ProcesserAnthropic error preserves partial metrics in DB via RecordLog.
	logID2, err := SaveChatLog(ctx, models.ChatLog{
		Name:   "test-model",
		Status: consts.StatusRunning,
		Style:  consts.StyleAnthropic,
	})
	if err != nil {
		t.Fatalf("SaveChatLog 2: %v", err)
	}
	sseBody := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":42}}}\n\n" +
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"evicted\"}}\n\n"
	pr2, pw2 := io.Pipe()
	tee2 := io.TeeReader(strings.NewReader(sseBody), pw2)
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		RecordLog(ctx, time.Now(), pr2, ProcesserAnthropic, logID2, Before{Stream: true}, false, false)
	}()
	var dst2 bytes.Buffer
	if _, err := io.Copy(&dst2, tee2); err != nil {
		t.Fatalf("io.Copy 2 failed: %v", err)
	}
	_ = pw2.Close()
	<-done2
	if dst2.String() != sseBody {
		t.Fatalf("copied2 = %q, want %q", dst2.String(), sseBody)
	}
	table, err := models.LocateChatLogTable(ctx, logID2)
	if err != nil {
		t.Fatalf("LocateChatLogTable: %v", err)
	}
	var got models.ChatLog
	if err := models.DB.Table(table).Where("id = ?", logID2).First(&got).Error; err != nil {
		t.Fatalf("query chat log: %v", err)
	}
	if got.Status != consts.StatusError || !strings.Contains(got.Error, "evicted") {
		t.Fatalf("got status=%q error=%q, want error containing evicted", got.Status, got.Error)
	}
	if got.Usage.PromptTokens != 42 || got.Size == 0 {
		t.Fatalf("expected partial metrics preserved in DB, got prompt=%d size=%d", got.Usage.PromptTokens, got.Size)
	}
}
