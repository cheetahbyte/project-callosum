package tui

// MCPState is how a server's row is marked.
type MCPState int

const (
	// MCPConnected indicates that the server is connected.
	MCPConnected MCPState = iota
	// MCPWaiting means not connected yet, or an action on it is running.
	MCPWaiting
	// MCPNeedsLogin means the server needs authentication.
	MCPNeedsLogin
	// MCPFailed means the connection failed.
	MCPFailed
	// MCPOff means the server is disabled in mcp.json or for this session.
	MCPOff
)

// MCPRow is one MCP server as the panel shows it: where it runs, and its
// state in a few words.
type MCPRow struct {
	Name   string
	Target string
	Status string
	State  MCPState
}

const mcpNameMax, mcpTargetMax = 20, 36

// MCP is the panel of the session's MCP servers: one row per server, and the
// count of connected ones in the top edge.
type MCP struct {
	rows  []MCPRow
	sel   int
	top   int
	title string
}

// NewMCP returns an empty MCP server panel.
func NewMCP() *MCP { return &MCP{} }

// Update replaces the rows, keeping the selection on the same server.
func (p *MCP) Update(rows []MCPRow, title string) {
	name := ""
	if r, ok := p.Selected(); ok {
		name = r.Name
	}
	p.rows, p.title = rows, title
	p.sel = min(p.sel, max(0, len(rows)-1))
	for i, r := range rows {
		if r.Name == name {
			p.sel = i
		}
	}
}

// Move shifts the selection by d rows, stopping at either end.
func (p *MCP) Move(d int) {
	p.sel = max(0, min(len(p.rows)-1, p.sel+d))
}

// Selected returns the selected server and reports whether there is one.
func (p *MCP) Selected() (MCPRow, bool) {
	if p.sel < 0 || p.sel >= len(p.rows) {
		return MCPRow{}, false
	}
	return p.rows[p.sel], true
}

// PanelTitle returns the panel title with the current connection summary.
func (p *MCP) PanelTitle(int) string {
	return styleBold + "MCP servers" + styleBoldOff + "  " + styleDim + escapeAll(p.title) + styleDimOff
}

func mcpDot(s MCPState) string {
	switch s {
	case MCPConnected:
		return styleGreenFg + "●" + StyleFgOff
	case MCPNeedsLogin:
		return StyleWarm + "●" + StyleFgOff
	case MCPFailed:
		return StyleError + "●" + StyleFgOff
	case MCPOff:
		return styleDim + "○" + styleDimOff
	case MCPWaiting:
		return styleDim + "●" + styleDimOff
	}
	return styleDim + "●" + styleDimOff
}

// RenderMenu draws the visible server rows at the given width and row limit.
func (p *MCP) RenderMenu(width, maxRows int) []string {
	l := newPanelLayout(max(1, width))
	maxRows = max(1, maxRows)
	nameW, targetW := 0, 0
	for _, r := range p.rows {
		nameW = max(nameW, displayWidth(escapeAll(r.Name)))
		targetW = max(targetW, displayWidth(escapeAll(r.Target)))
	}
	nameW, targetW = min(nameW, mcpNameMax), min(targetW, mcpTargetMax)
	if l.content-2-nameW-2*menuGap-targetW < 16 {
		targetW = 0
	}
	avail := max(1, min(len(p.rows), maxRows))
	p.top = scrollWindow(p.sel, p.top, len(p.rows), avail)
	es := make([]panelEntry, 0, avail)
	for i := p.top; i < min(len(p.rows), p.top+avail); i++ {
		r := p.rows[i]
		es = append(es, panelEntry{file: func(w int, sel bool) string {
			name := truncate(escapeAll(r.Name), nameW)
			name += spaces(nameW - displayWidth(name))
			if sel {
				name = StyleAccent + styleBold + name + styleBoldOff + StyleFgOff
			} else if r.State == MCPOff {
				name = styleDim + name + styleDimOff
			}
			s := mcpDot(r.State) + " " + name
			if targetW > 0 {
				t := truncate(escapeAll(r.Target), targetW)
				s += spaces(menuGap) + styleDim + t + spaces(targetW-displayWidth(t)) + styleDimOff
			}
			status := escapeAll(r.Status)
			switch r.State {
			case MCPNeedsLogin:
				status = StyleWarm + status + StyleFgOff
			case MCPFailed:
				status = StyleError + status + StyleFgOff
			case MCPConnected, MCPWaiting, MCPOff:
				status = styleDim + status + styleDimOff
			}
			s += spaces(menuGap) + status
			return truncate(s, w)
		}})
	}
	return l.entries(es, p.sel-p.top, p.top > 0, p.top+avail < len(p.rows), false)
}
