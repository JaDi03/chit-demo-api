package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/crypto"

	"github.com/JaDi03/chit/chain"
	"github.com/JaDi03/chit/provider"
	"github.com/JaDi03/chit/x402"
)

type fakeReader struct{}

func (fakeReader) GetChannel(uint64) (chain.Channel, error) {
	return chain.Channel{}, chain.ErrNotFound
}

func newTestHandler(t *testing.T) http.Handler {
	t.Helper()
	return newTestHandlerSplits(t, "g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5:10000")
}

func newTestHandlerSplits(t *testing.T, splits string) http.Handler {
	t.Helper()
	net, err := chain.LookupNetwork("dev")
	if err != nil {
		t.Fatalf("lookup network: %v", err)
	}
	store, err := provider.OpenStore(filepath.Join(t.TempDir(), "chit.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})
	p, err := provider.New(provider.Config{
		Network: net,
		Splits:  splits,
	}, store, fakeReader{})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	return newMux(p, net, splits, 1000, 2000)
}

func TestHealth(t *testing.T) {
	h := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body struct {
		Status  string `json:"status"`
		Network string `json:"network"`
		Realm   string `json:"realm"`
		Splits  string `json:"splits"`
		Prices  struct {
			Weather int64 `json:"weather"`
			Doc     int64 `json:"doc"`
		} `json:"prices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Status != "ok" || body.Network != "dev" {
		t.Fatalf("unexpected health body: %+v", body)
	}
	if body.Prices.Weather != 1000 || body.Prices.Doc != 2000 {
		t.Fatalf("unexpected prices: %+v", body.Prices)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	h := newTestHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestPaidEndpointsReturn402(t *testing.T) {
	h := newTestHandler(t)

	cases := []struct {
		path   string
		amount string
	}{
		{path: "/weather", amount: "1000"},
		{path: "/doc", amount: "2000"},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusPaymentRequired {
				t.Fatalf("status = %d, want 402", rec.Code)
			}
			hdr := rec.Header().Get(x402.HeaderRequired)
			if hdr == "" {
				t.Fatalf("missing %s header", x402.HeaderRequired)
			}
			var pr x402.PaymentRequired
			if err := x402.Decode(hdr, &pr); err != nil {
				t.Fatalf("decode payment required: %v", err)
			}
			if len(pr.Accepts) == 0 {
				t.Fatal("expected at least one accept requirement")
			}
			got := pr.Accepts[0]
			if got.Scheme != x402.Scheme || got.Amount != tc.amount || got.Network != x402.Network("dev") {
				t.Fatalf("unexpected requirement: %+v", got)
			}
		})
	}
}

// a provider with two receivers offers exactly that split, so the agent's
// channel and every Settle pay both
func TestSplitOfferNamesBothReceivers(t *testing.T) {
	author := crypto.AddressFromPreimage([]byte("author")).String()
	operator := crypto.AddressFromPreimage([]byte("operator")).String()
	splits := author + ":8000," + operator + ":2000"
	h := newTestHandlerSplits(t, splits)
	req := httptest.NewRequest(http.MethodGet, "/doc", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402", rec.Code)
	}
	var pr x402.PaymentRequired
	if err := x402.Decode(rec.Header().Get(x402.HeaderRequired), &pr); err != nil {
		t.Fatalf("decode payment required: %v", err)
	}
	if len(pr.Accepts) == 0 || pr.Accepts[0].Extra.Splits != splits {
		t.Fatalf("offer splits = %+v, want %q", pr.Accepts, splits)
	}
}

func TestGnokeyHomeFollowsGNOHOME(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GNOHOME", dir)
	got, err := resolveGnokeyHome("")
	if err != nil || got != dir {
		t.Fatalf("resolveGnokeyHome = %q, %v; want %q", got, err, dir)
	}
	if got, _ := resolveGnokeyHome("custom"); got != "custom" {
		t.Fatalf("flag value ignored: got %q", got)
	}
}

func TestValidateCity(t *testing.T) {
	if !validateCity("Lima") || !validateCity("San Jose") || !validateCity("Aix-en-Provence") {
		t.Fatal("expected valid cities to pass")
	}
	if validateCity("") {
		t.Fatal("expected empty city to fail")
	}
	if validateCity(strings.Repeat("a", 65)) {
		t.Fatal("expected overly long city to fail")
	}
	if validateCity("Lima\n") || validateCity("Lima123") || validateCity("Lima;drop") {
		t.Fatal("expected control chars, digits, and punctuation to fail")
	}
}
