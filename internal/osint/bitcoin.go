package osint

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// BlockstreamBase is Blockstream's public Bitcoin API (Esplora); it needs
// no key. Tests point it at a local server.
var BlockstreamBase = "https://blockstream.info/api"

// IsBitcoin tells a main-network Bitcoin address (not a testnet one).
func IsBitcoin(a string) bool {
	return !strings.HasPrefix(a, "0x") && !strings.HasPrefix(a, "tb1") && a != "" && (a[0] == '1' || a[0] == '3' || strings.HasPrefix(a, "bc1"))
}

// btc writes satoshis as bitcoins.
func btc(sat int64) string {
	s := fmt.Sprintf("%.8f", float64(sat)/1e8)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s + " BTC"
}

// bitcoinSection is an address's balance and transactions as the network
// has them.
func bitcoinSection(ctx context.Context, a string) Section {
	sec := Section{Title: "On the network", Source: "blockstream.info (the public Bitcoin blockchain)"}
	type stats struct {
		Funded   int64 `json:"funded_txo_sum"`
		Spent    int64 `json:"spent_txo_sum"`
		TxCount  int   `json:"tx_count"`
		Received int   `json:"funded_txo_count"`
	}
	var r struct {
		Chain   stats `json:"chain_stats"`
		Mempool stats `json:"mempool_stats"`
	}
	err := getJSON(ctx, BlockstreamBase+"/address/"+url.PathEscape(a), &r)
	if err != nil {
		sec.Err = err.Error()
		return sec
	}
	add := func(f string, x ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, x...)) }
	if r.Chain.TxCount == 0 && r.Mempool.TxCount == 0 {
		add("never used: no transaction to or from the address")
		return sec
	}
	add("balance: %s", btc(r.Chain.Funded-r.Chain.Spent))
	add("received in all: %s in %d payments; transactions: %d", btc(r.Chain.Funded), r.Chain.Received, r.Chain.TxCount)
	if r.Mempool.TxCount > 0 {
		add("not yet confirmed: %d transactions, %s in, %s out", r.Mempool.TxCount, btc(r.Mempool.Funded), btc(r.Mempool.Spent))
	}
	var txs []struct {
		Status struct {
			Confirmed bool  `json:"confirmed"`
			Time      int64 `json:"block_time"`
		} `json:"status"`
	}
	if getJSON(ctx, BlockstreamBase+"/address/"+url.PathEscape(a)+"/txs", &txs) == nil {
		for _, t := range txs { // the newest first
			if t.Status.Confirmed && t.Status.Time > 0 {
				add("last transaction: %s", time.Unix(t.Status.Time, 0).UTC().Format("2006-01-02 15:04 UTC"))
				break
			}
		}
	}
	return sec
}
