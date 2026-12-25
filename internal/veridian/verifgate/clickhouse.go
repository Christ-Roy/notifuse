package verifgate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var tableRx = regexp.MustCompile(`^[a-z_]+\.[a-z0-9_]+$`)

// ClickHouse lit la vue des verdicts par l'interface HTTP de ClickHouse, en lecture seule. L'adresse passe en
// paramètre de requête typé ({email:String}) : jamais concaténée dans le SQL.
type ClickHouse struct {
	URL      string
	User     string
	Password string
	Table    string
	Client   *http.Client
}

type chRow struct {
	Verdict   *string          `json:"verdict"`
	Confirmed *json.RawMessage `json:"confirmed"`
	CheckedTS *json.Number     `json:"checked_ts"`
}

// Lookup : le verdict de l'adresse, Found=false si la vue n'a aucune ligne pour elle.
func (s ClickHouse) Lookup(ctx context.Context, email string) (Verdict, error) {
	if !tableRx.MatchString(s.Table) {
		return Verdict{}, fmt.Errorf("table de verdicts mal formée : %q", s.Table)
	}
	// La vue d'envoi ne rend que des verdicts confirmés : elle n'a pas de colonne confirmed. La vue brute la porte.
	cols := "verdict, toUnixTimestamp(checked_at) AS checked_ts"
	if s.Table == rawTable {
		cols = "verdict, confirmed, toUnixTimestamp(checked_at) AS checked_ts"
	}
	q := "SELECT " + cols + " FROM " + s.Table + " WHERE email = {email:String} LIMIT 2 FORMAT JSONEachRow"
	params := url.Values{"database": {"odh"}, "param_email": {email}, "readonly": {"1"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/?"+params.Encode(), strings.NewReader(q))
	if err != nil {
		return Verdict{}, err
	}
	req.Header.Set("X-ClickHouse-User", s.User)
	if s.Password != "" {
		req.Header.Set("X-ClickHouse-Key", s.Password)
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Verdict{}, fmt.Errorf("ClickHouse injoignable : %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return Verdict{}, fmt.Errorf("réponse ClickHouse illisible : %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Verdict{}, fmt.Errorf("ClickHouse HTTP %d : %s", resp.StatusCode, firstLine(body))
	}
	return parseRows(body, s.Table != rawTable)
}

// parseRows : confirmedByView quand la vue ne rend que des verdicts confirmés (vue d'envoi, sans colonne confirmed).
func parseRows(body []byte, confirmedByView bool) (Verdict, error) {
	var lines []string
	for _, l := range strings.Split(string(body), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	switch len(lines) {
	case 0:
		return Verdict{}, nil
	case 1:
	default:
		return Verdict{}, errors.New("vue des verdicts : plusieurs lignes pour une adresse")
	}
	dec := json.NewDecoder(strings.NewReader(lines[0]))
	dec.UseNumber()
	var r chRow
	if err := dec.Decode(&r); err != nil {
		return Verdict{}, fmt.Errorf("ligne de verdict illisible : %w", err)
	}
	if r.Verdict == nil || r.CheckedTS == nil || (!confirmedByView && r.Confirmed == nil) {
		return Verdict{}, errors.New("ligne de verdict sans verdict, confirmed ou checked_at")
	}
	confirmed := confirmedByView
	if !confirmedByView {
		var err error
		if confirmed, err = parseBool(*r.Confirmed); err != nil {
			return Verdict{}, err
		}
	}
	ts, err := r.CheckedTS.Int64()
	if err != nil || ts <= 0 {
		return Verdict{}, fmt.Errorf("checked_at illisible : %q", r.CheckedTS.String())
	}
	return Verdict{Found: true, Verdict: strings.TrimSpace(*r.Verdict), Confirmed: confirmed, CheckedAt: time.Unix(ts, 0).UTC()}, nil
}

// parseBool : `confirmed` est un UInt8 (0/1) dans la table ; un booléen JSON est accepté aussi. Toute autre valeur est
// illisible, jamais « confirmé ».
func parseBool(raw json.RawMessage) (bool, error) {
	switch strings.TrimSpace(string(raw)) {
	case "1", "true":
		return true, nil
	case "0", "false":
		return false, nil
	}
	return false, fmt.Errorf("confirmed illisible : %s", string(raw))
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}
