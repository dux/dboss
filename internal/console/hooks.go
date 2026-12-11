package console

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dboss/internal/config"
	"dboss/internal/httpx"
	"dboss/internal/logx"
	"dboss/internal/ops"
)

// handleHook accepts a signed ping at /hooks/<app>/<hook> and starts the hook. It is the one
// console route outside the session flow: the Git host cannot carry a session, so the hook's own
// secret is the credential. The request body is read raw for the GitHub HMAC.
func (h *Handler) handleHook(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/hooks/")
	parts := strings.Split(rest, "/")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHookBody))
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		http.NotFound(w, r)
		return
	}
	app, hookName := parts[0], parts[1]
	if hookName == config.PRHook {
		h.handlePRHook(w, r, app, body)
		return
	}
	secret, err := h.service.HookToken(app, hookName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !h.hookAuthorized(w, r, secret, body) {
		return
	}
	// GitHub sends a ping event when the webhook is created; acknowledge it without running.
	if r.Header.Get("X-GitHub-Event") == "ping" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event": "ping", "app": app, "hook": hookName})
		return
	}
	if _, err := h.service.Do(ops.Request{Method: ops.ActionHookRun, App: app, Hook: hookName, Actor: "hook:" + app + "/" + hookName}); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "app": app, "hook": hookName})
}

// handleHookStatus answers GET /hooks/<app>/<hook> with the hook's last result, whether it is
// still running or restarting the app, and its output tail. It takes the same token as the ping,
// so `dboss deploy git` can wait for the deploy it started. The ping URL is left out: it
// carries the token.
func (h *Handler) handleHookStatus(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/hooks/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		http.NotFound(w, r)
		return
	}
	app, hookName := parts[0], parts[1]
	secret, err := h.service.HookToken(app, hookName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !h.hookAuthorized(w, r, secret, nil) {
		return
	}
	hooks, err := h.service.Hooks(app)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	for _, info := range hooks {
		if info.Name == hookName {
			info.URL = ""
			writeJSON(w, http.StatusOK, info)
			return
		}
	}
	http.NotFound(w, r)
}

// handlePRHook turns a pull request event into pr-deploy or pr-close for the app's copy. It reads
// a GitHub pull_request body, or the query params action and ref from any other caller. It answers
// 202 at once and runs the action in the background, since a checkout and a first start outlast
// the Git host's webhook timeout.
func (h *Handler) handlePRHook(w http.ResponseWriter, r *http.Request, app string, body []byte) {
	secret, err := h.service.PRHookToken(app)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !h.hookAuthorized(w, r, secret, body) {
		return
	}
	action, ref := r.URL.Query().Get("action"), r.URL.Query().Get("ref")
	switch r.Header.Get("X-GitHub-Event") {
	case "ping":
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event": "ping", "app": app, "hook": config.PRHook})
		return
	case "pull_request":
		var event struct {
			Action string `json:"action"`
			Number int    `json:"number"`
		}
		if err := json.Unmarshal(body, &event); err != nil {
			writeError(w, http.StatusBadRequest, "invalid pull_request body: "+err.Error())
			return
		}
		action, ref = event.Action, strconv.Itoa(event.Number)
	}
	method := ops.ActionPRDeploy
	switch action {
	case "closed":
		method = ops.ActionPRClose
	case "", "opened", "reopened", "synchronize", "ready_for_review":
	default:
		// Edits, labels and reviews change no code; a closed pull request must not come back.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ignored": action, "app": app, "hook": config.PRHook})
		return
	}
	if _, err := config.ParsePRRef(ref); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	go func() {
		if _, err := h.service.Do(ops.Request{Method: method, App: app, Ref: ref, Actor: "hook:" + app + "/" + config.PRHook}); err != nil {
			logx.Warnf("%s %s %s: %v", method, app, ref, err)
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "app": app, "hook": config.PRHook, "action": method, "ref": ref})
}

// hookAuthorized accepts either a GitHub HMAC signature over the raw body or a bearer token in
// the query, Authorization header or X-Gitlab-Token, made with the webhook token or tokens.dboss.
// Every comparison is constant time and runs under the token throttle, and with neither token set
// every ping is refused. A refused ping is answered here.
func (h *Handler) hookAuthorized(w http.ResponseWriter, r *http.Request, webhook string, body []byte) bool {
	secrets := []string{webhook, h.service.DbossToken()}
	result := h.checkToken(w, r, func() bool { return hookSigned(r, secrets, body) })
	switch result {
	case tokenLimited:
		http.Error(w, tokenRetry(w), http.StatusTooManyRequests)
	case tokenWrong:
		http.Error(w, "forbidden", http.StatusUnauthorized)
	}
	return result == tokenOK
}

func hookSigned(r *http.Request, secrets []string, body []byte) bool {
	if signature := r.Header.Get("X-Hub-Signature-256"); strings.HasPrefix(signature, "sha256=") {
		presented := []byte(strings.TrimPrefix(signature, "sha256="))
		found := false
		for _, secret := range secrets {
			if secret == "" {
				continue
			}
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(body)
			if hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), presented) {
				found = true
			}
		}
		return found
	}
	token := r.URL.Query().Get("token")
	if token == "" {
		token = httpx.BearerToken(r)
	}
	if token == "" {
		token = r.Header.Get("X-Gitlab-Token")
	}
	return tokenIn(token, secrets...)
}

func (h *Handler) hooks(w http.ResponseWriter, r *http.Request) {
	app := strings.TrimSpace(r.URL.Query().Get("app"))
	if app == "" {
		writeError(w, http.StatusBadRequest, "app is required")
		return
	}
	infos, err := h.service.Hooks(app)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hooks": infos, "updated_at": time.Now().UTC()})
}

func (h *Handler) hookRun(w http.ResponseWriter, r *http.Request, session authSession) {
	if !h.requireCSRF(w, r, session) {
		return
	}
	request, ok := h.decodeHookAction(w, r)
	if !ok {
		return
	}
	if _, err := h.service.Do(ops.Request{Method: ops.ActionHookRun, App: request.App, Hook: request.Hook, Actor: session.Email}); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type hookAction struct {
	App  string `json:"app"`
	Hook string `json:"hook"`
}

func (h *Handler) decodeHookAction(w http.ResponseWriter, r *http.Request) (hookAction, bool) {
	var request hookAction
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return request, false
	}
	request.App, request.Hook = strings.TrimSpace(request.App), strings.TrimSpace(request.Hook)
	if request.App == "" || request.Hook == "" {
		writeError(w, http.StatusBadRequest, "app and hook are required")
		return request, false
	}
	return request, true
}
