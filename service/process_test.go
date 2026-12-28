package service

import (
	"context"
	"strings"
	"testing"
	"time"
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

// 没有 message_stop 的截断流（如代理中途淘汰）必须报错，不能记成 success + 0 tokens。
func TestProcesserAnthropicTruncatedStream(t *testing.T) {
	truncated := strings.Split(anthropicCompleteStream, "event: message_stop")[0]
	_, _, err := ProcesserAnthropic(context.Background(), strings.NewReader(truncated), true, time.Now())
	if err == nil {
		t.Fatal("expected error for stream without message_stop")
	}
	if !strings.Contains(err.Error(), "message_stop") {
		t.Fatalf("error = %v, want mention of message_stop", err)
	}
}

// 上游 SSE error 事件必须报错。
func TestProcesserAnthropicErrorEvent(t *testing.T) {
	body := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"relay stream evicted: consumer backlog full\"}}\n\n"
	_, _, err := ProcesserAnthropic(context.Background(), strings.NewReader(body), true, time.Now())
	if err == nil {
		t.Fatal("expected error for anthropic error event")
	}
	if !strings.Contains(err.Error(), "evicted") {
		t.Fatalf("error = %v, want underlying error message", err)
	}
}
