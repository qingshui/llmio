package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/samber/lo"
	"llmio/consts"
	"llmio/models"
)

func TestMultiTypeProviderModelsAndRouting(t *testing.T) {
	setupRoutingDB(t)
	ctx := context.Background()

	m1 := seedModel(t, "shared-model", 0)
	m2 := seedModel(t, "res-only-model", 0)
	m3 := seedModel(t, "gemini-only-model", 0)

	seedProvider(t, 10, "openai,anthropic")
	seedProvider(t, 11, "openai-res")
	seedProvider(t, 12, "gemini")

	seedAssoc(t, m1.ID, 10, 0, true, true, true)
	seedAssoc(t, m2.ID, 11, 0, true, true, true)
	seedAssoc(t, m3.ID, 12, 0, true, true, true)

	// ModelsByTypes should match exact tokens inside comma-separated provider types.
	openaiModels, err := ModelsByTypes(ctx, consts.StyleOpenAI, consts.StyleOpenAIRes)
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := lo.Map(openaiModels, func(m models.Model, _ int) uint { return m.ID })
	wantOpenAI := []uint{m1.ID, m2.ID}
	slices.Sort(gotIDs)
	slices.Sort(wantOpenAI)
	if !slices.Equal(gotIDs, wantOpenAI) {
		t.Fatalf("ModelsByTypes(openai, openai-res) = %v, want %v", gotIDs, wantOpenAI)
	}

	anthropicModels, err := ModelsByTypes(ctx, consts.StyleAnthropic)
	if err != nil {
		t.Fatal(err)
	}
	gotIDs = lo.Map(anthropicModels, func(m models.Model, _ int) uint { return m.ID })
	if !slices.Equal(gotIDs, []uint{m1.ID}) {
		t.Fatalf("ModelsByTypes(anthropic) = %v, want [%d]", gotIDs, m1.ID)
	}

	geminiModels, err := ModelsByTypes(ctx, consts.StyleGemini)
	if err != nil {
		t.Fatal(err)
	}
	gotIDs = lo.Map(geminiModels, func(m models.Model, _ int) uint { return m.ID })
	if !slices.Equal(gotIDs, []uint{m3.ID}) {
		t.Fatalf("ModelsByTypes(gemini) = %v, want [%d]", gotIDs, m3.ID)
	}

	// Routing must match openai and anthropic on provider 10, and NOT confuse openai with openai-res.
	before := Before{Model: "shared-model", toolCall: true, structuredOutput: true, image: true}
	for _, style := range []string{consts.StyleOpenAI, consts.StyleAnthropic} {
		meta, _, err := ProvidersWithMetaBymodelsName(allowAllCtx(), style, before, 0)
		if err != nil {
			t.Fatalf("expected style %s to route to multi-type provider, got err: %v", style, err)
		}
		if _, ok := meta.ProviderMap[10]; !ok {
			t.Fatalf("expected provider 10 in ProviderMap for style %s, got %v", style, meta.ProviderMap)
		}
	}

	if _, _, err := ProvidersWithMetaBymodelsName(allowAllCtx(), consts.StyleOpenAIRes, before, 0); err == nil {
		t.Fatal("expected openai-res NOT to route to openai,anthropic provider")
	}
	if _, _, err := ProvidersWithMetaBymodelsName(allowAllCtx(), consts.StyleGemini, before, 0); err == nil {
		t.Fatal("expected gemini NOT to route to openai,anthropic provider")
	}

	// openai-res provider must NOT match openai requests.
	resBefore := Before{Model: "res-only-model", toolCall: true, structuredOutput: true, image: true}
	if _, _, err := ProvidersWithMetaBymodelsName(allowAllCtx(), consts.StyleOpenAI, resBefore, 0); err == nil {
		t.Fatal("expected openai NOT to route to openai-res provider")
	}
}

func TestBalanceChatUsesRequestStyleForMultiTypeProvider(t *testing.T) {
	setupRoutingDB(t)
	ctx := context.Background()

	var (
		mu       sync.Mutex
		requests []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.URL.Path+"|auth="+r.Header.Get("Authorization")+"|xkey="+r.Header.Get("x-api-key")+"|ver="+r.Header.Get("anthropic-version"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	cfgBytes, _ := json.Marshal(map[string]string{
		"base_url": srv.URL + "/v1",
		"api_key":  "test-key",
		"version":  "2023-06-01",
	})
	p := models.Provider{
		Name:   "multi",
		Type:   "openai,anthropic,openai-res",
		Config: string(cfgBytes),
		Status: lo.ToPtr(true),
	}
	p.ID = 1
	if err := models.DB.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	m1 := models.Model{Name: "m1", MaxRetry: 1, TimeOut: 10, Strategy: consts.BalancerLottery}
	if err := models.DB.Create(&m1).Error; err != nil {
		t.Fatal(err)
	}
	mp := models.ModelWithProvider{
		ModelID:          m1.ID,
		ProviderID:       1,
		ProviderModel:    "up",
		ToolCall:         lo.ToPtr(true),
		StructuredOutput: lo.ToPtr(true),
		Image:            lo.ToPtr(true),
		Status:           lo.ToPtr(true),
		Weight:           1,
	}
	if err := models.DB.Create(&mp).Error; err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		style string
		body  string
		want  string
	}{
		{consts.StyleOpenAI, `{"model":"m1","messages":[{"role":"user","content":"hi"}]}`, "/v1/chat/completions|auth=Bearer test-key|xkey=|ver="},
		{consts.StyleOpenAIRes, `{"model":"m1","input":"hi"}`, "/v1/responses|auth=Bearer test-key|xkey=|ver="},
		{consts.StyleAnthropic, `{"model":"m1","messages":[{"role":"user","content":"hi"}]}`, "/v1/messages|auth=|xkey=test-key|ver=2023-06-01"},
	}

	for _, tc := range cases {
		before := Before{Model: "m1", raw: []byte(tc.body), toolCall: true, structuredOutput: true, image: true}
		meta, _, err := ProvidersWithMetaBymodelsName(allowAllCtx(), tc.style, before, 0)
		if err != nil {
			t.Fatalf("style %s routing failed: %v", tc.style, err)
		}
		res, logRow, err := BalanceChat(ctx, time.Now(), tc.style, before, *meta, models.ReqMeta{})
		if err != nil {
			t.Fatalf("style %s BalanceChat failed: %v", tc.style, err)
		}
		res.Body.Close()
		if logRow.Style != tc.style {
			t.Fatalf("logRow.Style = %q, want %q", logRow.Style, tc.style)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	for i, tc := range cases {
		if requests[i] != tc.want {
			t.Fatalf("request[%d] = %q, want %q", i, requests[i], tc.want)
		}
	}
}
