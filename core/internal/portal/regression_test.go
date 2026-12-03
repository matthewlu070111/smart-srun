package portal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Low -- connectivityHost must match endpoints case-insensitively and after
// Address() normalization so scheme-less or uppercase endpoints are not
// misidentified as campus portals.
func TestDetectEnvironmentRecognizesCaseInsensitiveAndSchemelessConnectivityHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generate_204" {
			// Redirect back to the same connectivity host in uppercase.
			w.Header().Set("Location", strings.ToUpper(r.Host)+"/redirect")
			w.Header().Set("Location", "http://"+strings.ToUpper(r.Host)+"/landing")
			w.WriteHeader(http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><body>hello</body></html>"))
	}))
	defer server.Close()

	// Pass scheme-less host as endpoint.
	schemeless := strings.TrimPrefix(server.URL, "http://") + "/generate_204"
	env, err := DetectEnvironment(t.Context(), server.Client(), []string{schemeless}, nil)
	if err != nil {
		t.Fatalf("DetectEnvironment: %v", err)
	}
	if env.OK || env.BaseURL != "" {
		t.Fatalf("connectivity host was treated as campus portal: %+v", env)
	}
}
