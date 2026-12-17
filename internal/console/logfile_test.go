package console

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dboss/internal/supervisor"
)

// logFileFixture writes app log files under a temp app dir and points a snapshot at it. It also
// drops a file outside ./log, which the endpoint must never serve.
func logFileFixture(t *testing.T) (handler *Handler, cookie *http.Cookie, session authSession) {
	t.Helper()
	dir := t.TempDir()
	logDir := filepath.Join(dir, "log")
	if err := os.MkdirAll(filepath.Join(logDir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string]string{
		filepath.Join(logDir, "production.log"):        "first line\nsecond line\n",
		filepath.Join(logDir, "nested", "worker.log"):  "nested line\n",
		filepath.Join(dir, "secret.txt"):               "secret",
	} {
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manager := &fakeManager{snapshots: []supervisor.Snapshot{{Name: "sinatra", State: supervisor.Running, Dir: dir}}}
	handler = newTestHandler(t, manager, nil)
	cookie, session = sessionCookie(t, handler)
	return handler, cookie, session
}

func TestLogFileServesTheTailWithoutAnOffset(t *testing.T) {
	handler, cookie, session := logFileFixture(t)
	response := call(t, handler, cookie, session, http.MethodGet, "/ui/log/file?app=sinatra&file=production.log", "")
	if response.Code != http.StatusOK {
		t.Fatalf("log file = %d %s", response.Code, response.Body.String())
	}
	var body struct {
		Name  string `json:"name"`
		Size  int64  `json:"size"`
		Start int64  `json:"start"`
		End   int64  `json:"end"`
		Data  string `json:"data"`
		EOF   bool   `json:"eof"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Name != "production.log" || body.Size != int64(len("first line\nsecond line\n")) {
		t.Fatalf("unexpected meta: %+v", body)
	}
	if body.Data != "first line\nsecond line\n" || !body.EOF || body.Start != 0 {
		t.Fatalf("unexpected window: %+v", body)
	}
}

func TestLogFileReadsAnOffsetWindow(t *testing.T) {
	handler, cookie, session := logFileFixture(t)
	// Offset 6 is the start of "line\nsecond line\n"; limit 4 returns "line".
	response := call(t, handler, cookie, session, http.MethodGet, "/ui/log/file?app=sinatra&file=production.log&offset=6&limit=4", "")
	var body struct {
		Start int64  `json:"start"`
		End   int64  `json:"end"`
		Data  string `json:"data"`
		EOF   bool   `json:"eof"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Start != 6 || body.End != 10 || body.Data != "line" || body.EOF {
		t.Fatalf("unexpected window: %+v", body)
	}
}

func TestLogFileReadsANestedFile(t *testing.T) {
	handler, cookie, session := logFileFixture(t)
	response := call(t, handler, cookie, session, http.MethodGet, "/ui/log/file?app=sinatra&file=nested/worker.log", "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "nested line") {
		t.Fatalf("nested file = %d %s", response.Code, response.Body.String())
	}
}

func TestLogFileRefusesPathsOutsideLog(t *testing.T) {
	handler, cookie, session := logFileFixture(t)
	for _, target := range []string{
		"/ui/log/file?app=sinatra&file=../secret.txt",
		"/ui/log/file?app=sinatra&file=../dboss.yaml",
		"/ui/log/file?app=sinatra&file=unknown",
		"/ui/log/file?app=missing&file=production.log",
	} {
		response := call(t, handler, cookie, session, http.MethodGet, target, "")
		if response.Code != http.StatusNotFound && response.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want a refusal", target, response.Code, response.Body.String())
		}
	}
}

func TestLogFileRequiresParams(t *testing.T) {
	handler, cookie, session := logFileFixture(t)
	for _, target := range []string{"/ui/log/file", "/ui/log/file?app=sinatra", "/ui/log/file?file=production.log"} {
		if response := call(t, handler, cookie, session, http.MethodGet, target, ""); response.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d, want 400", target, response.Code)
		}
	}
}

func TestLogFileRequiresASession(t *testing.T) {
	handler, _, _ := logFileFixture(t)
	request := httptest.NewRequest(http.MethodGet, "http://dboss.lvh.me:8081/ui/log/file?app=sinatra&file=production.log", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code == http.StatusOK {
		t.Fatalf("unauthenticated log file read should be refused, got %d", response.Code)
	}
}
