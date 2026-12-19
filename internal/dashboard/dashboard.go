// Package dashboard exports a self-contained snapshot. It opens no port
// and loads no remote code, fonts, or market data.
package dashboard

import (
	"bytes"
	_ "embed"
	"html/template"
	"io"
	"os"

	"okx-mcp/internal/simulation"
)

//go:embed report.html
var source string

var page = template.Must(template.New("report").Parse(source))

func Write(path string, report simulation.BacktestReport) error {
	var buf bytes.Buffer
	if err := page.Execute(&buf, report); err != nil {
		return err
	}
	return writeNew(path, buf.Bytes())
}
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, bytes.NewReader(data))
	closeErr := f.Close()
	if err != nil {
		os.Remove(path)
		return err
	}
	return closeErr
}
