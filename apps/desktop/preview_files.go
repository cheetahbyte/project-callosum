//go:build preview

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/soma/pkg/wire"
	"github.com/egoist/mygo/ui"
)

const previewFilesPrompt = "Chart the dictation latency and send me the report."

var previewFileNames = []string{"latency-chart.png", "latency-report.pdf", "measurements.csv"}

const previewChart = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1200 675">
<rect width="1200" height="675" fill="#F6F1E7"/>
<g stroke="#DDD3C0" stroke-width="2"><path d="M110 180H1110"/><path d="M110 300H1110"/><path d="M110 420H1110"/></g>
<path d="M110 540H1110" stroke="#3B4A54" stroke-width="4"/>
<g fill="#E07A5F"><rect x="170" y="150" width="90" height="390" rx="12"/><rect x="490" y="190" width="90" height="350" rx="12"/><rect x="810" y="120" width="90" height="420" rx="12"/></g>
<g fill="#3D8B7D"><rect x="280" y="350" width="90" height="190" rx="12"/><rect x="600" y="370" width="90" height="170" rx="12"/><rect x="920" y="330" width="90" height="210" rx="12"/></g>
<path d="M325 320L645 340L965 300" fill="none" stroke="#3B4A54" stroke-width="6" stroke-linecap="round" stroke-linejoin="round"/>
<g fill="#F2CC8F" stroke="#3B4A54" stroke-width="5"><circle cx="325" cy="320" r="13"/><circle cx="645" cy="340" r="13"/><circle cx="965" cy="300" r="13"/></g>
<g fill="none" stroke="#3B4A54" stroke-width="7" stroke-linecap="round"><path d="M110 78V92"/><path d="M130 62V108"/><path d="M150 46V124"/><path d="M170 66V104"/><path d="M190 54V116"/><path d="M210 76V94"/></g>
<rect x="760" y="70" width="26" height="26" rx="6" fill="#E07A5F"/><rect x="800" y="70" width="110" height="26" rx="13" fill="#DDD3C0"/>
<rect x="940" y="70" width="26" height="26" rx="6" fill="#3D8B7D"/><rect x="980" y="70" width="110" height="26" rx="13" fill="#DDD3C0"/>
<g fill="#DDD3C0"><rect x="215" y="570" width="110" height="22" rx="11"/><rect x="535" y="570" width="110" height="22" rx="11"/><rect x="855" y="570" width="110" height="22" rx="11"/></g>
</svg>`

// filesReply attaches the demo files one by one, then answers.
func filesReply(req wire.StreamRequest, text string) string {
	asked, attached := text == previewFilesPrompt, 0
	for _, m := range req.Request.Messages {
		data, _ := json.Marshal(m)
		asked = asked || strings.Contains(string(data), previewFilesPrompt)
		if m.Role == "assistant" {
			attached += strings.Count(string(data), `"attach_file"`)
		}
	}
	switch {
	case !asked || text != previewFilesPrompt && attached == 0:
		return ""
	case attached < len(previewFileNames):
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"tool_call","callId":"file-%d","name":"attach_file","args":{"path":%q}}],"stopReason":"tool_calls"}`, attached, previewFileNames[attached])
	case attached == len(previewFileNames):
		return `{"role":"assistant","blocks":[{"type":"text","text":"Starting the recognizer early cuts the delay by about half. The chart compares three simulated runs, and the report and raw numbers are attached.\n\nClick the chart to enlarge it."}],"stopReason":"stop"}`
	default:
		return ""
	}
}

// seedFiles returns a data directory beside the project. The runtime refuses to
// attach files from inside its own.
func seedFiles(dir, project string) (dataDir string, err error) {
	svg, err := ui.ParseSVG([]byte(previewChart))
	if err != nil {
		return "", err
	}
	var chart bytes.Buffer
	if err = png.Encode(&chart, svg.Image(2400, 1350, color.Black)); err != nil {
		return "", err
	}
	contents := [][]byte{chart.Bytes(), previewReport(), []byte("run,before_ms,after_ms\n1,840,392\n2,790,368\n3,880,421\n")}
	for i, name := range previewFileNames {
		if err = os.WriteFile(filepath.Join(project, name), contents[i], 0o600); err != nil {
			return "", err
		}
	}
	dataDir = filepath.Join(dir, "d") // short, for the socket in it
	return dataDir, os.Mkdir(dataDir, 0o700)
}

// previewReport is a PDF of one page.
func previewReport() []byte {
	page := "BT /F1 26 Tf 60 720 Td (Dictation latency) Tj /F1 13 Tf 0 -36 Td (Median of three simulated runs: 840 ms before, 392 ms after.) Tj ET"
	var out bytes.Buffer
	var starts []int
	out.WriteString("%PDF-1.4\n")
	for i, body := range []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(page), page),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	} {
		starts = append(starts, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	table := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(starts)+1)
	for _, at := range starts {
		fmt.Fprintf(&out, "%010d 00000 n \n", at)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(starts)+1, table)
	return out.Bytes()
}
