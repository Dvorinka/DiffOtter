package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpenAIProviderUsageExactCost(t *testing.T) {
	cases := []struct {
		name      string
		usageJSON string
		wantKnown bool
		wantCost  float64
		wantUsage bool
	}{
		{
			name:      "exact cost accepted",
			usageJSON: `{"prompt_tokens":100,"completion_tokens":25,"total_tokens":125,"cost":0.0123}`,
			wantKnown: true, wantCost: 0.0123, wantUsage: true,
		},
		{
			name:      "zero cost accepted",
			usageJSON: `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":0}`,
			wantKnown: true, wantCost: 0, wantUsage: true,
		},
		{
			name:      "negative cost ignored",
			usageJSON: `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":-0.1}`,
			wantKnown: false, wantCost: 0, wantUsage: true,
		},
		{
			name:      "omitted cost unknown",
			usageJSON: `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}`,
			wantKnown: false, wantCost: 0, wantUsage: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"findings\":[]}"}}],"usage":` + tc.usageJSON + `}`))
			}))
			defer srv.Close()
			provider, err := NewOpenAICompatible(OpenAIConfig{Endpoint: srv.URL, Model: "m"})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := provider.Review(context.Background(), Request{})
			if err != nil {
				t.Fatalf("Review: %v", err)
			}
			if resp.Usage == nil || resp.Usage.UsageKnown != tc.wantUsage {
				t.Fatalf("usage = %+v", resp.Usage)
			}
			if resp.Usage.CostKnown != tc.wantKnown || resp.Usage.CostUSD != tc.wantCost {
				t.Fatalf("cost known=%t usd=%v, want %t/%v", resp.Usage.CostKnown, resp.Usage.CostUSD, tc.wantKnown, tc.wantCost)
			}
		})
	}
}
