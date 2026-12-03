package auth

import (
	"net/http"
	"testing"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
)

// H8 -- gateways often return domain prefixed with "@" (e.g. "@cmcc").
// Combining user_name and domain must trim the leading "@" so the identity
// matches EffectiveUsername ("20240001@cmcc") instead of "20240001@@cmcc".
func TestOnlineIdentityTrimsLeadingAtFromDomain(t *testing.T) {
	gateway := newFakeGateway(t)
	gateway.configure(func(g *fakeGateway) {
		g.onlineBody = `{"error":"ok","user_name":"20240001","domain":"@cmcc","online_ip":"10.0.0.77"}`
	})
	tx := transactionFor(t, gateway)

	identity, err := tx.Online(t.Context(), "20240001@cmcc")
	if err != nil {
		t.Fatalf("Online: %v", err)
	}
	if !identity.Present || identity.Username != "20240001@cmcc" {
		t.Fatalf("identity = %+v, want Present with Username 20240001@cmcc", identity)
	}
}

// H9 -- non-2xx HTTP status carrying a JSON body (such as a 502 reverse-proxy
// error) must be rejected as ProtocolInvalid, not parsed into AuthOffline.
func TestNon2xxHTTPStatusIsRejectedEvenWithJSONBody(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(*Transaction) error
	}{
		{"online", func(tx *Transaction) error {
			_, err := tx.Online(t.Context(), "20240001")
			return err
		}},
		{"logout", func(tx *Transaction) error {
			_, err := tx.Logout(t.Context(), "20240001", "10.0.0.77")
			return err
		}},
		{"challenge", func(tx *Transaction) error {
			_, err := tx.Challenge(t.Context(), "20240001")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := newFakeGateway(t)
			gateway.configure(func(g *fakeGateway) {
				g.status = http.StatusBadGateway
				g.rawBody = `{"error":"bad_gateway","message":"upstream error"}`
			})
			err := tc.call(transactionFor(t, gateway))
			if err == nil {
				t.Fatalf("%s accepted HTTP 502 JSON", tc.name)
			}
			if code, _ := domain.CodeOf(err); code != domain.CodeProtocolInvalid {
				t.Errorf("code = %s, want ProtocolInvalid", code)
			}
		})
	}
}

// H9 -- ecode-only already-online answers and JSON null res values.
func TestEcodeAlreadyOnlineAndNullRes(t *testing.T) {
	gateway := newFakeGateway(t)
	gateway.configure(func(g *fakeGateway) {
		g.loginBody = `{"res":null,"ecode":"E2620","error_msg":"IP has been online, please logout."}`
	})
	tx := transactionFor(t, gateway)
	challenge, err := tx.Challenge(t.Context(), "20240001")
	if err != nil {
		t.Fatalf("Challenge: %v", err)
	}
	res, err := tx.Login(t.Context(), Credentials{Username: "20240001", Password: "pw"}, Shape{}, challenge)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !res.AlreadyOnline {
		t.Errorf("AlreadyOnline = false, want true (code=%q msg=%q)", res.GatewayCode, res.GatewayMessage)
	}
	if res.GatewayCode == "null" {
		t.Errorf("GatewayCode = %q; JSON null res must not stringify to 'null'", res.GatewayCode)
	}
}
