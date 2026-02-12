package l402

import (
	"net/http"
	"testing"
)

func TestParseChallenge(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantErr    bool
		wantAmount int64
	}{
		{
			name:    "not 402",
			status:  200,
			body:    `{}`,
			wantErr: true,
		},
		{
			name:       "valid challenge",
			status:     402,
			body:       `{"invoice":"lnbc...","payment_hash":"abc123","amount_sats":21}`,
			wantErr:    false,
			wantAmount: 21,
		},
		{
			name:       "payment_request variant",
			status:     402,
			body:       `{"payment_request":"lnbc...","payment_hash":"abc123","price_sats":50}`,
			wantErr:    false,
			wantAmount: 50,
		},
		{
			name:    "missing invoice",
			status:  402,
			body:    `{"payment_hash":"abc123"}`,
			wantErr: true,
		},
		{
			name:    "missing payment_hash",
			status:  402,
			body:    `{"invoice":"lnbc..."}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := make(http.Header)
			ch, err := ParseChallenge(tt.status, h, []byte(tt.body))
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseChallenge() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && ch.AmountSats != tt.wantAmount {
				t.Errorf("ParseChallenge() amount = %d, want %d", ch.AmountSats, tt.wantAmount)
			}
		})
	}
}

func TestParseChallengeFromHeader(t *testing.T) {
	h := make(http.Header)
	h.Set("WWW-Authenticate", `L402 invoice="lnbc123..."`)

	ch, err := ParseChallenge(402, h, []byte(`{"payment_hash":"abc123"}`))
	if err != nil {
		t.Fatalf("ParseChallenge() error = %v", err)
	}
	if ch.Invoice != "lnbc123..." {
		t.Errorf("ParseChallenge() invoice = %q, want %q", ch.Invoice, "lnbc123...")
	}
}
