package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	diffotteroidc "github.com/Dvorinka/DiffOtter/internal/oidc"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestOIDCSignInAndLogoutAreAudited(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, m := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})
	session, csrf, status := loginFlow(t, s, issuer)
	if status != http.StatusFound || session == nil || csrf == nil {
		t.Fatalf("login status=%d session=%v csrf=%v", status, session, csrf)
	}
	page, err := m.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "auth.oidc.login", Outcome: store.AuditOutcomeSuccess})
	if err != nil || len(page.Events) != 1 || page.Events[0].PrincipalName != "alice" {
		t.Fatalf("sign-in events=%+v err=%v", page, err)
	}

	server := newTestServerWithMux(t, s)
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/auth/oidc/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(session)
	req.AddCookie(csrf)
	req.Header.Set(diffotteroidc.CSRFHeaderName, csrf.Value)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status=%d", resp.StatusCode)
	}
	page, err = m.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "auth.oidc.logout", Outcome: store.AuditOutcomeSuccess})
	if err != nil || len(page.Events) != 1 || page.Events[0].PrincipalName != "alice" {
		t.Fatalf("logout events=%+v err=%v", page, err)
	}
}

func TestOIDCSignInFailureIsAuditedWithoutCallbackSecrets(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, m := newTestOIDCServer(t, issuer, nil)
	server := newTestServerWithMux(t, s)
	resp, err := http.Get(server.URL + "/v1/auth/oidc/callback?state=super_secret_state&code=super_secret_code")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("callback status=%d", resp.StatusCode)
	}
	page, err := m.ListAuditEvents(context.Background(), store.AuditEventFilter{Action: "auth.oidc.login", Outcome: store.AuditOutcomeFailure})
	if err != nil || len(page.Events) != 1 || page.Events[0].Detail["reason"] != "invalid_state" {
		t.Fatalf("failure events=%+v err=%v", page, err)
	}
	raw, _ := json.Marshal(page)
	for _, forbidden := range []string{"super_secret_state", "super_secret_code"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("callback secret recorded: %s", raw)
		}
	}
}
