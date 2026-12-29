package main

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type icon struct {
	body string
	once sync.Once
	svg  *ui.SVG
}

func newIcon(body string) *icon { return &icon{body: body} }

func (i *icon) get() *ui.SVG {
	i.once.Do(func() {
		i.svg = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + i.body + `</svg>`))
	})
	return i.svg
}

var (
	iconSidebar    = newIcon(`<rect x="3" y="4" width="18" height="16" rx="3"/><path d="M9 4V20"/>`)
	iconPanel      = newIcon(`<rect x="3" y="4" width="18" height="16" rx="3"/><path d="M15 4V20"/>`)
	iconBack       = newIcon(`<path d="M15 18L9 12L15 6"/>`)
	iconForward    = newIcon(`<path d="M9 6L15 12L9 18"/>`)
	iconSearch     = newIcon(`<circle cx="11" cy="11" r="7"/><path d="M8.1 10.22A3 3 0 0 1 10.22 8.1"/><path d="M16 16L20 20"/>`)
	iconNewChat    = newIcon(`<path d="M11 4H7a3 3 0 0 0-3 3v10a3 3 0 0 0 3 3h10a3 3 0 0 0 3-3v-4"/><path d="M9 15L10.41 10.76L16.59 4.59A2 2 0 0 1 19.41 7.41L13.24 13.59Z"/><path d="M14.46 6.71L17.29 9.54"/>`)
	iconReview     = newIcon(`<circle cx="6" cy="6" r="2"/><circle cx="18" cy="18" r="2"/><path d="M12 6H16a2 2 0 0 1 2 2V12"/><path d="M12 18H8a2 2 0 0 1-2-2V12"/>`)
	iconRefresh    = newIcon(`<path d="M20.49 15A9 9 0 1 1 20.49 9"/><path d="M14 9H20V3"/>`)
	iconFolder     = newIcon(`<path d="M6 4H8.59A1 1 0 0 1 9.29 4.29L10.71 5.71A1 1 0 0 0 11.41 6H18A3 3 0 0 1 21 9V17A3 3 0 0 1 18 20H6A3 3 0 0 1 3 17V7A3 3 0 0 1 6 4Z"/><path d="M3 10H21"/>`)
	iconOpened     = newIcon(`<path d="M3 19V7a3 3 0 0 1 3-3h3l2 2h5a3 3 0 0 1 3 3v2"/><path d="M3.44 18.68L5.66 12.03A1.5 1.5 0 0 1 7.08 11H18.92A1.5 1.5 0 0 1 20.34 12.97L18.46 18.63A2 2 0 0 1 16.56 20H4.39A1 1 0 0 1 3.44 18.68Z"/>`)
	iconChat       = newIcon(`<path d="M7 4H17A4 4 0 0 1 21 8V13A4 4 0 0 1 17 17H9.7A2 2 0 0 0 8.45 17.44L4.16 20.87A.6.6 0 0 1 3.79 21H3.5A.5.5 0 0 1 3 20.5V8A4 4 0 0 1 7 4Z"/><path d="M8 11h0"/><path d="M12 11h0"/><path d="M16 11h0"/>`)
	iconChanges    = newIcon(`<path d="M12 4V14"/><path d="M7 9H17"/><path d="M7 19H17"/>`)
	iconSummary    = newIcon(`<path d="M4 6h0"/><path d="M4 12h0"/><path d="M4 18h0"/><path d="M8 6H20"/><path d="M8 12H20"/><path d="M8 18H16"/>`)
	iconBranch     = newIcon(`<circle cx="7" cy="5" r="2"/><circle cx="7" cy="19" r="2"/><circle cx="17" cy="7" r="2"/><path d="M7 7V17"/><path d="M17 9a4 4 0 0 1-4 4h-2a4 4 0 0 0-4 4"/>`)
	iconSide       = newIcon(`<path d="M7 4H17A4 4 0 0 1 21 8V13A4 4 0 0 1 17 17H9.7A2 2 0 0 0 8.45 17.44L4.16 20.87A.6.6 0 0 1 3.79 21H3.5A.5.5 0 0 1 3 20.5V8A4 4 0 0 1 7 4Z"/><path d="M12 7.9V12.1"/><path d="M9.5 10H14.5"/>`)
	iconFilter     = newIcon(`<path d="M6.17 5H17.83A1 1 0 0 1 18.59 6.65L14.12 11.86A.5.5 0 0 0 14 12.18V19A1 1 0 0 1 13 20H11A1 1 0 0 1 10 19V12.18A.5.5 0 0 0 9.88 11.86L5.41 6.65A1 1 0 0 1 6.17 5Z"/>`)
	iconTerminal   = newIcon(`<rect x="3" y="4" width="18" height="16" rx="3"/><path d="M7 9L10 12L7 15"/><path d="M12 15H16"/>`)
	iconComputer   = newIcon(`<path d="M4 17V6a3 3 0 0 1 3-3h10a3 3 0 0 1 3 3v11"/><path d="M3 17H21v1a3 3 0 0 1-3 3H6a3 3 0 0 1-3-3Z"/><path d="M12 7h0"/>`)
	iconAttach     = newIcon(`<path d="M13.77 10.73L8.11 16.39C7.33 17.17 7.33 18.44 8.11 19.22C8.89 20 10.16 20 10.94 19.22L17.3 12.85C18.87 11.29 18.87 8.76 17.3 7.2C15.74 5.63 13.21 5.63 11.65 7.2L4.58 14.27"/>`)
	iconPlus       = newIcon(`<path d="M12 5V19"/><path d="M5 12H19"/>`)
	iconSend       = newIcon(`<path d="M12 20V4"/><path d="M6 10L12 4L18 10"/>`)
	iconStop       = newIcon(`<rect x="5" y="5" width="14" height="14" rx="4"/>`)
	iconCheck      = newIcon(`<path d="M4 12L9 17L20 6"/>`)
	iconCopy       = newIcon(`<path d="M4 12.24A3 3 0 0 1 3 10V6a3 3 0 0 1 3-3h4a3 3 0 0 1 2.24 1"/><rect x="8" y="8" width="12" height="12" rx="3"/>`)
	iconPin        = newIcon(`<path d="M9.5 3H14.5A1.5 1.5 0 0 1 16 4.5V7.76A1 1 0 0 0 16.11 8.21L17.91 11.83A1.5 1.5 0 0 1 16.57 14H7.43A1.5 1.5 0 0 1 6.09 11.83L7.89 8.21A1 1 0 0 0 8 7.76V4.5A1.5 1.5 0 0 1 9.5 3Z"/><path d="M8 8H16"/><path d="M12 14V21"/>`)
	iconClose      = newIcon(`<path d="M6 6L18 18"/><path d="M18 6L6 18"/>`)
	iconQuestion   = newIcon(`<circle cx="12" cy="12" r="9"/><path d="M10 9.5a2.5 2.5 0 1 1 4.1 1.92C12.6 12.1 12 12.6 12 13"/><path d="M12 17h0"/>`)
	iconPencil     = newIcon(`<path d="M4 20L5.77 14.7L15.67 4.8A2.5 2.5 0 0 1 19.2 8.33L9.3 18.23Z"/><path d="M4.71 19.29L6.47 17.53"/><path d="M5.77 14.7L9.3 18.23"/>`)
	iconServer     = newIcon(`<rect x="3" y="4" width="18" height="16" rx="4"/><path d="M3 12H21"/><path d="M7 8h0"/><path d="M7 16h0"/><path d="M11 8H17"/><path d="M11 16H17"/>`)
	iconSettings   = newIcon(`<path d="M13.5 3.63L18.5 6.52A3 3 0 0 1 20 9.11V14.89A3 3 0 0 1 18.5 17.48L13.5 20.37A3 3 0 0 1 10.5 20.37L5.5 17.48A3 3 0 0 1 4 14.89V9.11A3 3 0 0 1 5.5 6.52L10.5 3.63A3 3 0 0 1 13.5 3.63Z"/><circle cx="12" cy="12" r="3"/>`)
	iconAccount    = newIcon(`<circle cx="12" cy="12" r="9"/><circle cx="12" cy="10" r="3"/><path d="M6.34 19C7.8 17.7 9.8 17 12 17s4.2.7 5.66 2"/>`)
	iconUsage      = newIcon(`<path d="M5.29 19A9 9 0 1 1 18.71 19"/><path d="M3 13H5.5"/><path d="M12 4V6.5"/><path d="M21 13H18.5"/><path d="M12 13L15.54 9.46"/><circle cx="12" cy="13" r="1"/>`)
	iconAppearance = newIcon(`<circle cx="12" cy="12" r="3"/><path d="M19 12H21"/><path d="M16.91 16.91L18.36 18.36"/><path d="M12 19V21"/><path d="M7.09 16.91L5.64 18.36"/><path d="M5 12H3"/><path d="M7.09 7.09L5.64 5.64"/><path d="M12 5V3"/><path d="M16.91 7.09L18.36 5.64"/>`)
	iconKeyboard   = newIcon(`<rect x="3" y="5" width="18" height="14" rx="3"/><path d="M7 9H9"/><path d="M13 9h0"/><path d="M17 9h0"/><path d="M7 15h0"/><path d="M11 15H17"/>`)
	iconArrowLeft  = newIcon(`<path d="M20 12H4"/><path d="M10 18L4 12L10 6"/>`)
	iconToday      = newIcon(`<rect x="3" y="5" width="18" height="16" rx="3"/><path d="M8 3V5"/><path d="M16 3V5"/><path d="M3 9H21"/><path d="M8 13h0"/><path d="M12 13h0"/><path d="M16 13h0"/><path d="M8 17h0"/><path d="M12 17h0"/>`)
	iconFeedback   = newIcon(`<path d="M7 3H17A4 4 0 0 1 21 7V14A3 3 0 0 1 18 17H15.75A1.5 1.5 0 0 0 14.55 17.6L12.8 19.93A1 1 0 0 1 11.2 19.93L9.45 17.6A1.5 1.5 0 0 0 8.25 17H6A3 3 0 0 1 3 14V7A4 4 0 0 1 7 3Z"/><path d="M8 8H16"/><path d="M8 12H13"/>`)
	iconClock      = newIcon(`<circle cx="12" cy="12" r="9"/><path d="M12 7V12L15 14"/>`)
	iconTarget     = newIcon(`<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="4"/>`)
	iconDone       = newIcon(`<circle cx="12" cy="12" r="9"/><path d="M8 12L11 15L16 10"/>`)
	iconFailed     = newIcon(`<circle cx="12" cy="12" r="9"/><path d="M9 9L15 15"/><path d="M15 9L9 15"/>`)
	iconStopped    = newIcon(`<circle cx="12" cy="12" r="9"/><path d="M8 12H16"/>`)
	iconArchive    = newIcon(`<rect x="3" y="3" width="18" height="5" rx="2"/><path d="M5 8V17a3 3 0 0 0 3 3h8a3 3 0 0 0 3-3V8"/><path d="M10 13H14"/>`)
	iconMore       = newIcon(`<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>`)
	iconMark       = newIcon(`<g transform="scale(.5)" stroke="none" fill="currentColor"><path d="M21 9.85V13.8C18.52 16.48 17 20.06 17 24C17 27.94 18.52 31.52 21 34.2V38.15C19.44 38.7 17.75 39 16 39C7.72 39 1 32.28 1 24C1 15.72 7.72 9 16 9C17.75 9 19.44 9.3 21 9.85Z"/><path d="M31 24C31 20.06 29.48 16.48 27 13.8V9.85C28.56 9.3 30.25 9 32 9C40.28 9 47 15.72 47 24C47 32.28 40.28 39 32 39C30.25 39 28.56 38.7 27 38.15V34.2C29.48 31.52 31 27.94 31 24Z"/></g>`)
)

func iconView(i *icon, color s.Color) ui.Element {
	return ui.Box().Draw(func(p *ui.Painter, r ui.Rect) {
		p.Icon(i.get(), r, color)
	})
}
