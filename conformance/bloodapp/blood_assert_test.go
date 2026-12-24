package bloodapp

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func bloodMust(t *testing.T, err error, context string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", context, err)
	}
}

func bloodCheck(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}

func bloodDecodeJSONLine(t *testing.T, output string, target any) {
	t.Helper()
	if err := json.Unmarshal(bloodJSONLine(t, output), target); err != nil {
		t.Fatalf("decode JSON line=%q err=%v", output, err)
	}
}

func bloodRunWorkspaceOK(t *testing.T, args ...string) string {
	t.Helper()
	output, err := runBloodWorkspaceCLI(t, args...)
	if err != nil {
		t.Fatalf("workspace command %v: %v\n%s", args, err, output)
	}
	return output
}

func bloodRunWorkspaceFail(t *testing.T, args ...string) string {
	t.Helper()
	output, err := runBloodWorkspaceCLI(t, args...)
	if err == nil {
		t.Fatalf("workspace command %v unexpectedly succeeded: %s", args, output)
	}
	return output
}

func bloodHTTPGet(t *testing.T, url string) []byte {
	t.Helper()
	resp, err := http.Get(url)
	bloodMust(t, err, "GET "+url)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return body
}

func bloodInspectOutbox(t *testing.T, endpoint string) (int, []map[string]any, []map[string]any) {
	t.Helper()
	body := bloodHTTPGet(t, endpoint+"/_stow/inspect")
	var inspect struct {
		OutboxPending  int              `json:"outbox_pending"`
		OutboxEntries  []map[string]any `json:"outbox_entries"`
		OutboxPrepared []map[string]any `json:"outbox_prepared"`
	}
	bloodMust(t, json.Unmarshal(body, &inspect), "decode outbox inspect")
	return inspect.OutboxPending, inspect.OutboxEntries, inspect.OutboxPrepared
}

func bloodRunWorkspaceFailContains(t *testing.T, want string, args ...string) string {
	t.Helper()
	output := bloodRunWorkspaceFail(t, args...)
	bloodCheck(t, strings.Contains(output, want), "workspace command %v output=%q want %q", args, output, want)
	return output
}

func bloodAdminPost(t *testing.T, url string) []byte {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, nil)
	bloodMust(t, err, "admin request")
	req.Header.Set("X-Stow-Admin", "admin-secret")
	resp, err := http.DefaultClient.Do(req)
	bloodMust(t, err, "admin post")
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	bloodCheck(t, resp.StatusCode == http.StatusOK, "admin post status=%d body=%s", resp.StatusCode, body)
	return body
}

func parseReadyFields(line string) map[string]string {
	fields := map[string]string{}
	for _, token := range strings.Fields(strings.TrimPrefix(line, "STOW_READY")) {
		key, value, found := strings.Cut(token, "=")
		if found {
			fields[key] = value
		}
	}
	return fields
}

// envWithout drops the named variables, so a developer's own STOW_* settings
// cannot stand in for the provisioning a test is asserting is missing.
func envWithout(keys ...string) []string {
	drop := map[string]bool{}
	for _, key := range keys {
		drop[key] = true
	}
	env := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if drop[name] {
			continue
		}
		env = append(env, entry)
	}
	return env
}
