package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	keymaster "github.com/amxv/keymaster/resource"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var transport = mcp.NewStreamableHTTPHandler(
	func(*http.Request) *mcp.Server { return makeServer() },
	&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
)

// keymasterConfig reads KEYMASTER_ISSUER, MCP_RESOURCE_URL and
// KEYMASTER_OWNER_SUBJECT. Tests replace it with a test issuer.
var keymasterConfig = keymaster.ConfigFromEnv

// verifiers keeps one verifier per configuration so a warm function instance
// reuses its cached keymaster signing keys across requests.
var verifiers struct {
	sync.Mutex
	key string
	v   *keymaster.Verifier
}

func verifier() (*keymaster.Verifier, error) {
	config, err := keymasterConfig()
	if err != nil {
		return nil, err
	}
	key := strings.Join([]string{config.Issuer, config.Resource, config.OwnerSubject, string(config.JWKS)}, "\x00")
	verifiers.Lock()
	defer verifiers.Unlock()
	if verifiers.v != nil && verifiers.key == key {
		return verifiers.v, nil
	}
	v, err := keymaster.New(config)
	if err != nil {
		return nil, err
	}
	verifiers.key, verifiers.v = key, v
	return v, nil
}

// Handler serves protected resource metadata, the MCP tool and the draft MCP
// Events methods. Every MCP request needs a keymaster access token issued for
// this server. Missing or invalid configuration fails closed.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex")
		v, err := verifier()
		if err != nil {
			http.Error(w, "MCP endpoint not configured", http.StatusServiceUnavailable)
			return
		}
		// Vercel rewrites the metadata paths to this function with a marker.
		if r.URL.Query().Get("keymaster") == "metadata" || v.IsMetadataPath(r.URL.Path) {
			v.MetadataHandler().ServeHTTP(w, r)
			return
		}
		v.Protect(mcpHandler).ServeHTTP(w, r)
	})
}

// mcpHandler runs after the bearer token has been verified. Events currently
// have to be handled outside the Go SDK because its server capability schema
// has no top-level events field.
var mcpHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		transport.ServeHTTP(w, r)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil || len(body) > 1<<20 {
		http.Error(w, "Invalid request size", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var request struct {
		Method string          `json:"method"`
		ID     json.RawMessage `json:"id"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(body, &request) != nil {
		transport.ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(request.Method, "events/") {
		handleEventRPC(w, r, request.Method, request.ID, request.Params)
		return
	}
	if request.Method == "initialize" || request.Method == "server/discover" {
		// ChatGPT discovers events from initialize on legacy MCP and from
		// server/discover on MCP 2.0 (2026-07-28). The upstream Go SDK does
		// not expose the draft events capability in its typed schema, so
		// advertise it in both handshake responses. Keep all other fields
		// and version negotiation owned by the SDK.
		recorder := httptest.NewRecorder()
		transport.ServeHTTP(recorder, r)
		result := recorder.Result()
		defer result.Body.Close()
		out := recorder.Body.Bytes()
		if result.StatusCode == http.StatusOK {
			var envelope map[string]json.RawMessage
			if json.Unmarshal(out, &envelope) == nil && len(envelope["result"]) != 0 {
				var payload map[string]json.RawMessage
				if json.Unmarshal(envelope["result"], &payload) == nil {
					var capabilities map[string]json.RawMessage
					if json.Unmarshal(payload["capabilities"], &capabilities) == nil {
						capabilities["events"] = json.RawMessage(`{}`)
						payload["capabilities"], _ = json.Marshal(capabilities)
						envelope["result"], _ = json.Marshal(payload)
						out, _ = json.Marshal(envelope)
					}
				}
			}
		}
		for key, values := range result.Header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(result.StatusCode)
		_, _ = w.Write(out)
		return
	}
	transport.ServeHTTP(w, r)
})
