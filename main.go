package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gnolang/gno/gno.land/pkg/gnoclient"
	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	"github.com/gnolang/gno/tm2/pkg/crypto/keys"

	"github.com/JaDi03/chit/chain"
	"github.com/JaDi03/chit/provider"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:8080", "HTTP listen address")
	networkName := flag.String("network", "dev", "network name: dev, onyx-1, or gnoland-1")
	rpcURL := flag.String("rpc", "", "optional RPC URL override")
	realmPath := flag.String("realm", "", "optional realm path override")
	splits := flag.String("splits", "", "required canonical splits, e.g. g1...:10000")
	dbPath := flag.String("db", "chit.db", "SQLite store path")
	weatherPrice := flag.Int64("weather-price", 1000, "price in ugnot per /weather call")
	docPrice := flag.Int64("doc-price", 2000, "price in ugnot per /doc call")
	settleKey := flag.String("settle-key", "", "optional gnokey account name to sign Settle transactions")
	gnokeyHome := flag.String("gnokey-home", "", "optional gnokey home directory (default: gnokey's)")
	settleEvery := flag.Duration("settle-every", 0, "optional interval to run SettleAll automatically when -settle-key is set")
	settleGasWanted := flag.Int64("settle-gas-wanted", 0, "optional gas wanted override for Settle")
	settleGasFee := flag.String("settle-gas-fee", "", "optional gas fee override for Settle, e.g. 2000000ugnot")
	flag.Parse()

	if *splits == "" {
		return errors.New("-splits is required (e.g. g1...:10000)")
	}
	if *weatherPrice <= 0 || *docPrice <= 0 {
		return errors.New("-weather-price and -doc-price must be positive")
	}

	net, err := chain.LookupNetwork(*networkName)
	if err != nil {
		return err
	}
	if *rpcURL != "" {
		net.RPCURL = *rpcURL
	}
	if *realmPath != "" {
		net.Realm = *realmPath
	}
	if *settleGasWanted > 0 {
		net.SettleGasWanted = *settleGasWanted
	}
	if *settleGasFee != "" {
		net.SettleGasFee = *settleGasFee
	}

	var signer gnoclient.Signer
	if *settleKey != "" {
		home, err := resolveGnokeyHome(*gnokeyHome)
		if err != nil {
			return err
		}
		kb, err := keys.NewKeyBaseFromDir(home)
		if err != nil {
			return fmt.Errorf("open gnokey home %q: %w", home, err)
		}
		signer = gnoclient.SignerFromKeybase{
			Keybase:  kb,
			Account:  *settleKey,
			Password: os.Getenv("PROVIDER_KEY_PASSWORD"),
			ChainID:  net.ChainID,
		}
	}

	client, err := chain.Dial(net, signer, 30*time.Second)
	if err != nil {
		return err
	}

	store, err := provider.OpenStore(*dbPath)
	if err != nil {
		return err
	}
	defer func() {
		if err := store.Close(); err != nil {
			log.Printf("close store: %v", err)
		}
	}()

	p, err := provider.New(provider.Config{
		Network: net,
		Splits:  *splits,
	}, store, client)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if *settleKey != "" {
		if *settleEvery > 0 {
			go runPeriodicSettle(ctx, p, client, *settleEvery)
		}
		go runStdinSettle(ctx, p, client)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newMux(p, net, *splits, *weatherPrice, *docPrice),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server shutdown: %v", err)
		}
	}()

	log.Printf("listening on http://%s (network=%s realm=%s)", *addr, net.ChainID, net.Realm)
	if *settleKey != "" {
		log.Printf("settlement enabled with key %q; type 'settle' and press Enter to settle now", *settleKey)
	}
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// the default is the same home gnokey uses (GNOHOME, else the user config dir)
func resolveGnokeyHome(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	return gnoenv.HomeDir(), nil
}

func runPeriodicSettle(ctx context.Context, p *provider.Provider, client *chain.Client, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			settleOnce(ctx, p, client)
		}
	}
}

func runStdinSettle(ctx context.Context, p *provider.Provider, client *chain.Client) {
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		if strings.EqualFold(strings.TrimSpace(scanner.Text()), "settle") {
			settleOnce(ctx, p, client)
		}
	}
}

func settleOnce(ctx context.Context, p *provider.Provider, client *chain.Client) {
	results, err := p.SettleAll(ctx, client)
	if err != nil {
		log.Printf("settle all: %v", err)
		return
	}
	if len(results) == 0 {
		log.Printf("settle all: no channels ready to settle")
		return
	}
	for _, r := range results {
		log.Printf("settle channel=%d amount=%d tx=%s err=%v", r.ChannelID, r.Amount, r.Tx, r.Err)
	}
}

func newMux(p *provider.Provider, net chain.Network, splits string, weatherPrice, docPrice int64) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		writeJSON(w, http.StatusOK, false, map[string]any{
			"status":  "ok",
			"network": net.ChainID,
			"realm":   net.Realm,
			"splits":  splits,
			"prices": map[string]int64{
				"weather": weatherPrice,
				"doc":     docPrice,
			},
		})
	})

	weatherHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		city := strings.TrimSpace(r.URL.Query().Get("city"))
		if city == "" {
			city = "Lima"
		}
		if !validateCity(city) {
			writeJSON(w, http.StatusBadRequest, true, map[string]string{
				"error": "invalid city: use up to 64 letters, spaces, or hyphens",
			})
			return
		}
		writeJSON(w, http.StatusOK, true, map[string]any{
			"city":      city,
			"tempC":     19,
			"condition": "clear",
			"updatedAt": time.Now().UTC().Format(time.RFC3339),
		})
	})

	docHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		writeJSON(w, http.StatusOK, true, map[string]any{
			"title":   "Chit Paid Document Sample",
			"summary": "Off-chain payment channels settle batched HTTP 402 receipts in one on-chain transaction.",
			"sections": []map[string]string{
				{
					"heading": "1. Channel Open",
					"body":    "The payer opens a channel in r/chit/v1 with an ephemeral Ed25519 key and receiver splits.",
				},
				{
					"heading": "2. Off-Chain Receipts",
					"body":    "Each paid request sends an accumulated receipt signed by the channel key over HTTPS.",
				},
				{
					"heading": "3. Settlement",
					"body":    "The provider submits the highest confirmed receipt once with Settle to collect all served calls.",
				},
			},
		})
	})

	mux.Handle("/weather", p.Protect(weatherPrice, weatherHandler))
	mux.Handle("/doc", p.Protect(docPrice, docHandler))
	return mux
}

func validateCity(city string) bool {
	if city == "" || len(city) > 64 || utf8.RuneCountInString(city) > 64 {
		return false
	}
	if !utf8.ValidString(city) {
		return false
	}
	for _, r := range city {
		if !unicode.IsLetter(r) && r != ' ' && r != '-' {
			return false
		}
	}
	return true
}

func methodNotAllowed(w http.ResponseWriter) {
	w.Header().Set("Allow", http.MethodGet)
	writeJSON(w, http.StatusMethodNotAllowed, false, map[string]string{
		"error": "method not allowed",
	})
}

func writeJSON(w http.ResponseWriter, status int, noStore bool, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if noStore {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
