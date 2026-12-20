// Command scalping runs a hypothetical Spot scenario without account access.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"regexp"
	"strings"
	"time"

	"okx-mcp/internal/mcpserver"
	"okx-mcp/internal/okx"
)

//go:embed tickers.json
var samples []byte

func main() {
	if err := run(os.Args[1:], os.Stdout, publicTickers, time.Now); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func publicTickers() ([]okx.Ticker, error) {
	client, err := okx.NewProductionClient(okx.Options{})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return client.Tickers(ctx, okx.InstSpot)
}

func historical(path string) ([]okx.Ticker, error) {
	data := samples
	if path != "" {
		var err error
		data, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
	}
	var resp struct {
		Code string       `json:"code"`
		Data []okx.Ticker `json:"data"`
	}
	if json.Unmarshal(data, &resp) != nil || resp.Code != "0" || resp.Data == nil {
		return nil, errors.New("réponse OKX invalide")
	}
	return resp.Data, nil
}

func run(args []string, w io.Writer, fetch func() ([]okx.Ticker, error), clock func() time.Time) error {
	fs := flag.NewFlagSet("scalping", flag.ContinueOnError)
	fs.SetOutput(w)
	live := fs.Bool("actualiser", false, "lire une fois les tickers publics OKX Spot sans clé")
	file := fs.String("json", "", "relire une réponse JSON OKX enregistrée")
	pairs := fs.String("paires", "BTC-USDT,ETH-USDT,SOL-USDT", "paires Spot USDT séparées par des virgules (aussi XRP, LINK et DOT avec une source externe)")
	var in mcpserver.ProfitabilityInput
	var liq mcpserver.LiquidityInput
	var fee string
	decimal := regexp.MustCompile("^[0-9]{1,20}([.][0-9]{1,20})?$")
	number := func(dst *string, name, value, help string) {
		*dst = value
		if value == "" {
			help += " (défaut --frais)"
		} else {
			help += " (défaut " + value + ")"
		}
		fs.Func(name, help, func(raw string) error {
			v := strings.ReplaceAll(strings.TrimSpace(raw), ",", ".")
			if !decimal.MatchString(v) {
				return errors.New("nombre décimal positif ou nul attendu")
			}
			*dst = v
			return nil
		})
	}
	number(&in.SizeUSDT, "taille", "500", "notionnel en USDT")
	number(&liq.MinVolume24hUSDT, "volume-min", "50000000", "volume minimal en USDT sur 24 h")
	number(&liq.MaxSpreadBps, "spread-max", "2", "écart maximal en pb")
	number(&fee, "frais", "10", "commission par ordre en pb")
	number(&in.BuyFeeBps, "frais-achat", "", "commission achat en pb, remplace --frais")
	number(&in.SellFeeBps, "frais-vente", "", "commission vente en pb, remplace --frais")
	number(&in.BuyPrice, "achat", "99", "prix d’achat fictif en USDT")
	number(&in.SellPrice, "vente", "100", "prix de vente fictif en USDT")
	number(&in.OtherCostsBps, "autres-couts", "4", "spread et glissement du scénario probabiliste en pb")
	number(&in.WinProbabilityPct, "proba", "60", "probabilité fictive de succès en pourcentage")
	number(&in.GainBps, "gain", "60", "gain brut en pb")
	number(&in.LossBps, "perte", "40", "perte brute en pb")
	if err := fs.Parse(args); err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if fs.NArg() != 0 || set["json"] && (*file == "" || *live) {
		return errors.New("arguments invalides, choisir une seule source")
	}
	if rat(fee).Cmp(big.NewRat(10000, 1)) >= 0 {
		return errors.New("frais hors limites")
	}
	if in.BuyFeeBps == "" {
		in.BuyFeeBps = fee
	}
	if in.SellFeeBps == "" {
		in.SellFeeBps = fee
	}
	result, err := mcpserver.SpotProfitability(in)
	if err != nil {
		return err
	}
	if !set["paires"] && (*live || *file != "") {
		*pairs += ",XRP-USDT,LINK-USDT,DOT-USDT"
	}
	wanted := map[string]bool{}
	for _, p := range strings.Split(*pairs, ",") {
		id := strings.ToUpper(strings.TrimSpace(p))
		if !wanted[id] {
			liq.Pairs = append(liq.Pairs, id)
			wanted[id] = true
		}
	}
	liq.SizeUSDT = in.SizeUSDT
	filter, err := mcpserver.NewTickerFilter(liq)
	if err != nil {
		return err
	}
	source := "relevés historiques non synchronisés"
	var rows []okx.Ticker
	var now *time.Time
	if *live {
		source = "lecture publique ponctuelle"
		rows, err = fetch()
		t := clock()
		now = &t
	} else {
		rows, err = historical(*file)
	}
	if err != nil {
		return err
	}
	index := map[string]okx.Ticker{}
	for _, q := range rows {
		if q.InstType != okx.InstSpot || !wanted[q.InstID] {
			continue
		}
		if _, ok := index[q.InstID]; ok {
			return fmt.Errorf("paire en double %s", q.InstID)
		}
		index[q.InstID] = q
	}
	var quotes []mcpserver.LiquidityResult
	for _, id := range liq.Pairs {
		q, ok := index[id]
		if !ok {
			fmt.Fprintln(w, id, "• pas de relevé")
			continue
		}
		r := filter.Measure(q, now)
		if r.Status == "unavailable" {
			msg := "relevé invalide ou carnet croisé"
			if r.Reasons[0] == "stale_ticker" || r.Reasons[0] == "future_ticker" {
				msg = "horodatage hors fenêtre, relevé ignoré"
			}
			fmt.Fprintln(w, id, "•", msg)
			continue
		}
		quotes = append(quotes, r)
	}
	if len(quotes) == 0 {
		return errors.New("aucun relevé utilisable, aucune substitution de données")
	}
	display(w, source, quotes, result)
	return nil
}

// Only validated decimals from the calculator reach the formatter.
func rat(s string) *big.Rat { r, _ := new(big.Rat).SetString(s); return r }
func signed(s string, n int) string {
	r := rat(s)
	if r.Sign() < 0 {
		return r.FloatString(n)
	}
	return "+" + r.FloatString(n)
}

func display(w io.Writer, source string, quotes []mcpserver.LiquidityResult, r mcpserver.ProfitabilityResult) {
	fmt.Fprintln(w, "OKX Spot •", source, "• aucun signal de trading")
	fmt.Fprintln(w, "Paire     Volume 24 h (M USDT)  Écart (pb)   Niv. 1 min (USDT)   Résultat du préfiltre")
	labels := map[string]string{"low_volume": "volume", "wide_spread": "spread", "insufficient_level": "niveau 1"}
	for _, q := range quotes {
		status := "à étudier"
		var reasons []string
		for _, key := range q.Reasons {
			reasons = append(reasons, labels[key])
		}
		if len(reasons) > 0 {
			status = "rejet : " + strings.Join(reasons, ", ")
		}
		v := rat(q.Volume24hUSDT)
		v.Quo(v, big.NewRat(1000000, 1))
		fmt.Fprintf(w, "%-9s %19s %11s %19s   %s\n", q.Instrument, v.FloatString(2), rat(q.SpreadBps).FloatString(4), rat(q.LevelUSDT).FloatString(2), status)
	}
	for _, q := range quotes {
		fmt.Fprintln(w, q.Instrument, q.ObservedAt.Format("2006-01-02T15:04:05.000-07:00"))
	}
	a, b, e := r.BuyThenSell, r.SellThenBuy, r.BinaryModel
	fmt.Fprintf(w, "Frais fictifs en pb • achat %s • vente %s\n", r.BuyFeeBps, r.SellFeeBps)
	fmt.Fprintln(w, "\nDeux scénarios indépendants, actif fictif, prix exécutés, hors arrondis de marché")
	fmt.Fprintf(w, "Achat puis vente • résultat net %s USDT sur %s USDT\n", signed(a.NetUSDT, 6), a.InitialUSDT)
	fmt.Fprintf(w, "Vente puis rachat • variation %s unité(s) sur %s vendues\n", signed(b.NetBase, 8), rat(b.SoldBase).FloatString(8))
	fmt.Fprintf(w, "Prix de rachat pour retrouver les unités vendues %s USDT\n", rat(b.BreakEvenBuyPrice).FloatString(8))
	fmt.Fprintln(w, "\nModèle binaire indépendant, coûts additifs approximatifs et exécution complète")
	fmt.Fprintf(w, "Coût %s pb • probabilité d’équilibre %s %% • espérance %s pb\n", rat(e.TotalCostBps).FloatString(2), rat(e.BreakEvenProbabilityPct).FloatString(2), signed(e.ExpectedNetBps, 2))
	fmt.Fprintf(w, "Espérance sur %s USDT = %s USDT par cycle\n", a.InitialUSDT, signed(e.ExpectedNetUSDT, 4))
	if rat(e.ExpectedNetBps).Sign() <= 0 {
		fmt.Fprintln(w, "Espérance non positive : abstention.")
	} else {
		fmt.Fprintln(w, "Espérance théorique positive : validation hors échantillon indispensable.")
	}
	fmt.Fprintln(w, "Aucun test historique de rentabilité. Aucune opération transmise.")
}
