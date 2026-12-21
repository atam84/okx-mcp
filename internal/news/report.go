package news

import (
	"bytes"
	_ "embed"
	"html/template"
	"os"
	"time"
)

//go:embed report.html
var reportHTML string
var report = template.Must(template.New("news").Funcs(template.FuncMap{
	"date": func(t int64) string { return time.UnixMilli(t).UTC().Format("2006-01-02 15:04") },
}).Parse(reportHTML))

func WriteReport(path string, r Results) error {
	totals := map[string]int{}
	for _, e := range r.Items {
		totals[e.Class.Tone]++
	}
	var b bytes.Buffer
	if err := report.Execute(&b, struct {
		Results
		Counts map[string]int
	}{r, totals}); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = b.WriteTo(f)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}
