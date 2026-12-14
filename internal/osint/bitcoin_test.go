package osint

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBitcoin: the balance, totals and last transaction from a fake
// Esplora; an unused address says so; Ethereum and testnet are not asked.
func TestBitcoin(t *testing.T) {
	const used = "bc1qexampleexampleexampleexampleexample0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/address/" + used:
			w.Write([]byte(`{"address":"x","chain_stats":{"funded_txo_count":3,"funded_txo_sum":150000000,"spent_txo_count":1,"spent_txo_sum":25000000,"tx_count":4},"mempool_stats":{"funded_txo_count":1,"funded_txo_sum":1000,"spent_txo_count":0,"spent_txo_sum":0,"tx_count":1}}`))
		case "/address/" + used + "/txs":
			w.Write([]byte(`[{"status":{"confirmed":false}},{"status":{"confirmed":true,"block_time":1733270400}}]`))
		case "/address/1ExampleUnusedAddressXXXXXXXXXXXXX":
			w.Write([]byte(`{"chain_stats":{"tx_count":0},"mempool_stats":{"tx_count":0}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := BlockstreamBase
	defer func() { BlockstreamBase = old }()
	BlockstreamBase = srv.URL
	s := bitcoinSection(context.Background(), used)
	got := strings.Join(s.Lines, "\n")
	for _, want := range []string{
		"balance: 1.25 BTC",
		"received in all: 1.5 BTC in 3 payments; transactions: 4",
		"not yet confirmed: 1 transactions, 0.00001 BTC in, 0 BTC out",
		"last transaction: 2024-12-04 00:00 UTC",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if u := bitcoinSection(context.Background(), "1ExampleUnusedAddressXXXXXXXXXXXXX"); len(u.Lines) != 1 || !strings.HasPrefix(u.Lines[0], "never used") {
		t.Errorf("unused: %+v", u)
	}
	for a, want := range map[string]bool{used: true, "3Example": true, "1Example": true, "0xabc": false, "tb1qexample": false, "": false} {
		if IsBitcoin(a) != want {
			t.Errorf("IsBitcoin(%q) = %v", a, !want)
		}
	}
}
