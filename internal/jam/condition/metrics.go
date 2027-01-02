package condition

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// Gauge is an extra gauge series the exposition appends (e.g. jam_studios).
// Series of one metric share Name: the exposition groups them under one
// HELP/TYPE header at the first series' position, with the first series'
// Help. A series with an invalid metric or label name, a repeated label, or a
// name the handler writes itself (jam_up, jam_attention_*) is dropped.
type Gauge struct {
	Name, Help string
	Labels     []Label // in order; none for a single-value gauge
	Value      float64
}

// Label is one name="value" pair on a Gauge series.
type Label struct{ Name, Value string }

var (
	labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
	metricName   = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	labelName    = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

// labelValue escapes v for a quoted label value. The text format requires
// UTF-8, so invalid sequences become U+FFFD.
func labelValue(v string) string {
	return labelEscaper.Replace(strings.ToValidUTF8(v, "\uFFFD"))
}

// MetricsHandler serves the Prometheus text exposition of the open conditions,
// gated on a static bearer token. Only GET/HEAD. The token check compares
// SHA-256 digests in constant time, so neither the token nor its length leaks
// through timing.
func MetricsHandler(t *Tracker, token string, gauges func() []Gauge) http.Handler {
	want := sha256.Sum256([]byte("Bearer " + token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if token == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var b strings.Builder
		b.WriteString("# HELP jam_up Jam is serving.\n# TYPE jam_up gauge\njam_up 1\n")
		open := t.Open()
		b.WriteString("# HELP jam_attention_condition An open operator-attention condition (always 1).\n# TYPE jam_attention_condition gauge\n")
		count := map[Severity]int{}
		for _, c := range open {
			count[c.Severity]++
			fmt.Fprintf(&b, "jam_attention_condition{key=\"%s\",kind=\"%s\",severity=\"%s\",summary=\"%s\",fix=\"%s\"} 1\n",
				labelValue(c.Key), labelValue(c.Kind()), labelValue(string(c.Severity)), labelValue(c.Summary), labelValue(c.Fix))
		}
		b.WriteString("# HELP jam_attention_open Open conditions by severity.\n# TYPE jam_attention_open gauge\n")
		for _, s := range []Severity{Critical, Warning, Info} {
			fmt.Fprintf(&b, "jam_attention_open{severity=%q} %d\n", string(s), count[s])
		}
		if gauges != nil {
			writeGauges(&b, gauges())
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(b.String()))
	})
}

// writeGauges writes gs grouped by name, enforcing the Gauge contract.
func writeGauges(b *strings.Builder, gs []Gauge) {
	var order []string
	byName := map[string][]Gauge{}
	for _, g := range gs {
		if !validGauge(g) {
			continue
		}
		if _, seen := byName[g.Name]; !seen {
			order = append(order, g.Name)
		}
		byName[g.Name] = append(byName[g.Name], g)
	}
	for _, name := range order {
		series := byName[name]
		help := helpEscaper.Replace(strings.ToValidUTF8(series[0].Help, "\uFFFD"))
		fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name)
		for _, g := range series {
			b.WriteString(name)
			for i, l := range g.Labels {
				sep := ","
				if i == 0 {
					sep = "{"
				}
				fmt.Fprintf(b, "%s%s=\"%s\"", sep, l.Name, labelValue(l.Value))
			}
			if len(g.Labels) > 0 {
				b.WriteByte('}')
			}
			fmt.Fprintf(b, " %g\n", g.Value)
		}
	}
}

// validGauge reports whether g's metric and label names are valid, its label
// names distinct, and its name not one the handler writes itself.
func validGauge(g Gauge) bool {
	if !metricName.MatchString(g.Name) || g.Name == "jam_up" || strings.HasPrefix(g.Name, "jam_attention_") {
		return false
	}
	seen := map[string]bool{}
	for _, l := range g.Labels {
		if !labelName.MatchString(l.Name) || strings.HasPrefix(l.Name, "__") || seen[l.Name] {
			return false
		}
		seen[l.Name] = true
	}
	return true
}
