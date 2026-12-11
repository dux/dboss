package console

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dboss/internal/supervisor"
)

func hookSignature(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestHookEndpointAcceptsQueryToken(t *testing.T) {
	manager := &fakeManager{hookSecrets: map[string]string{"sinatra/deploy": "tok3n"}}
	handler := newTestHandler(t, manager, nil)
	request := httptest.NewRequest(http.MethodPost, "http://dboss.lvh.me:8081/hooks/sinatra/deploy?token=tok3n", strings.NewReader(`{"ref":"main"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	if len(manager.actions) != 1 || manager.actions[0] != "hook-run sinatra deploy" {
		t.Fatalf("actions = %v", manager.actions)
	}
}

func TestHookEndpointAcceptsGitHubSignature(t *testing.T) {
	body := `{"ref":"refs/heads/main"}`
	manager := &fakeManager{hookSecrets: map[string]string{"sinatra/deploy": "s3cret"}}
	handler := newTestHandler(t, manager, nil)
	request := httptest.NewRequest(http.MethodPost, "http://dboss.lvh.me:8081/hooks/sinatra/deploy", strings.NewReader(body))
	request.Header.Set("X-Hub-Signature-256", hookSignature("s3cret", body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
}

// Without tokens.dboss no ping passes, not even a GitHub signature made with the empty key.
func TestHookEndpointRefusesEverythingWithoutAToken(t *testing.T) {
	manager := &fakeManager{hookSecrets: map[string]string{"sinatra/deploy": ""}}
	handler := newTestHandler(t, manager, nil)
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodPost, "http://dboss.lvh.me:8081/hooks/sinatra/deploy?token=", strings.NewReader(`{}`)),
		httptest.NewRequest(http.MethodPost, "http://dboss.lvh.me:8081/hooks/sinatra/deploy", strings.NewReader(`{}`)),
	} {
		request.Header.Set("X-Hub-Signature-256", hookSignature("", `{}`))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d", response.Code)
		}
	}
	if len(manager.actions) != 0 {
		t.Fatalf("action ran without a token: %v", manager.actions)
	}
}

func TestHookEndpointRejectsBadSecret(t *testing.T) {
	manager := &fakeManager{hookSecrets: map[string]string{"sinatra/deploy": "s3cret"}}
	handler := newTestHandler(t, manager, nil)
	request := httptest.NewRequest(http.MethodPost, "http://dboss.lvh.me:8081/hooks/sinatra/deploy?token=wrong", strings.NewReader(`{}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.Code)
	}
	if len(manager.actions) != 0 {
		t.Fatalf("action ran with a bad secret: %v", manager.actions)
	}
}

func TestHookEndpointAnswersPing(t *testing.T) {
	body := `{"zen":"keep it simple"}`
	manager := &fakeManager{hookSecrets: map[string]string{"sinatra/deploy": "s3cret"}}
	handler := newTestHandler(t, manager, nil)
	request := httptest.NewRequest(http.MethodPost, "http://dboss.lvh.me:8081/hooks/sinatra/deploy", strings.NewReader(body))
	request.Header.Set("X-Hub-Signature-256", hookSignature("s3cret", body))
	request.Header.Set("X-GitHub-Event", "ping")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	if len(manager.actions) != 0 {
		t.Fatalf("ping ran the hook: %v", manager.actions)
	}
}

func TestHookEndpointHidesUnknownHook(t *testing.T) {
	manager := &fakeManager{hookSecrets: map[string]string{"sinatra/deploy": "s3cret"}}
	handler := newTestHandler(t, manager, nil)
	request := httptest.NewRequest(http.MethodPost, "http://dboss.lvh.me:8081/hooks/sinatra/missing?token=s3cret", strings.NewReader(`{}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestHookEndpointOnlyAnswersOnTheManagementHost(t *testing.T) {
	manager := &fakeManager{hookSecrets: map[string]string{"sinatra/deploy": "tok"}}
	handler := newTestHandler(t, manager, nil)
	request := httptest.NewRequest(http.MethodPost, "http://other.lvh.me/hooks/sinatra/deploy?token=tok", strings.NewReader(`{}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestHookAPIRequiresSession(t *testing.T) {
	manager := &fakeManager{hooks: map[string][]supervisor.HookInfo{"sinatra": {{HookSnapshot: supervisor.HookSnapshot{Name: "deploy"}}}}}
	handler := newTestHandler(t, manager, nil)
	request := httptest.NewRequest(http.MethodGet, "http://dboss.lvh.me:8081/ui/hooks?app=sinatra", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code == http.StatusOK {
		t.Fatal("hooks API answered without a session")
	}
}

func TestHookStatusNeedsTheTokenAndHidesTheURL(t *testing.T) {
	manager := &fakeManager{
		hookSecrets: map[string]string{"sinatra/deploy": "tok3n"},
		hooks: map[string][]supervisor.HookInfo{"sinatra": {{
			HookSnapshot: supervisor.HookSnapshot{Name: "deploy", LastExit: 1, Restarting: true},
			URL:          "https://dboss.lvh.me/hooks/sinatra/deploy?token=tok3n",
			Output:       "fatal: Not possible to fast-forward",
		}}},
	}
	handler := newTestHandler(t, manager, nil)
	status := func(path, token string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "http://dboss.lvh.me:8081"+path, nil)
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	if response := status("/hooks/sinatra/deploy", ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("no token: status = %d", response.Code)
	}
	if response := status("/hooks/sinatra/missing", "tok3n"); response.Code != http.StatusNotFound {
		t.Fatalf("unknown hook: status = %d", response.Code)
	}
	response := status("/hooks/sinatra/deploy", "tok3n")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	for _, want := range []string{`"restarting":true`, `"last_exit":1`, "Not possible to fast-forward"} {
		if !strings.Contains(body, want) {
			t.Fatalf("status body misses %s: %s", want, body)
		}
	}
	if strings.Contains(body, "tok3n") {
		t.Fatalf("status leaked the ping URL: %s", body)
	}
	if len(manager.actions) != 0 {
		t.Fatalf("status ran something: %v", manager.actions)
	}
}

// The pr webhook maps a GitHub pull_request event and a plain query to the same actions.
func TestPRHookMapsEventsToActions(t *testing.T) {
	manager := &fakeManager{token: "tok3n", snapshots: []supervisor.Snapshot{{Name: "shop", PRHook: true}, {Name: "plain"}}}
	handler := newTestHandler(t, manager, nil)
	send := func(target, event, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "http://dboss.lvh.me:8081"+target, strings.NewReader(body))
		if event != "" {
			request.Header.Set("X-GitHub-Event", event)
			request.Header.Set("X-Hub-Signature-256", hookSignature("tok3n", body))
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	for name, tc := range map[string]struct {
		target, event, body string
		code                int
		want                string
	}{
		"github synchronize": {"/hooks/shop/pr", "pull_request", `{"action":"synchronize","number":12}`, http.StatusAccepted, `"action":"pr-deploy","app":"shop","hook":"pr","ok":true,"ref":"12"`},
		"github closed":      {"/hooks/shop/pr", "pull_request", `{"action":"closed","number":12}`, http.StatusAccepted, `"action":"pr-close"`},
		"github labeled":     {"/hooks/shop/pr", "pull_request", `{"action":"labeled","number":12}`, http.StatusOK, `"ignored":"labeled"`},
		"github ping":        {"/hooks/shop/pr", "ping", `{}`, http.StatusOK, `"event":"ping"`},
		"query deploy":       {"/hooks/shop/pr?token=tok3n&ref=1a2b3c4", "", ``, http.StatusAccepted, `"action":"pr-deploy","app":"shop","hook":"pr","ok":true,"ref":"1a2b3c4"`},
		"query close":        {"/hooks/shop/pr?token=tok3n&ref=12&action=closed", "", ``, http.StatusAccepted, `"action":"pr-close"`},
		"query without ref":  {"/hooks/shop/pr?token=tok3n", "", ``, http.StatusBadRequest, `invalid ref`},
		"wrong token":        {"/hooks/shop/pr?token=nope&ref=12", "", ``, http.StatusUnauthorized, ``},
		"app without pr":     {"/hooks/plain/pr?token=tok3n&ref=12", "", ``, http.StatusNotFound, ``},
		"old host hook":      {"/hooks/github_pr?token=tok3n&branch=x", "", ``, http.StatusNotFound, ``},
	} {
		response := send(tc.target, tc.event, tc.body)
		if response.Code != tc.code || !strings.Contains(response.Body.String(), tc.want) {
			t.Errorf("%s: %d %s", name, response.Code, response.Body.String())
		}
	}
}
