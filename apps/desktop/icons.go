package main

import (
	"sync"

	"github.com/egoist/mygo/plugins/sfsymbols"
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
		i.svg = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` + i.body + `</svg>`))
	})
	return i.svg
}

var (
	iconSidebar    = newIcon(`<rect x="3" y="4.5" width="18" height="15" rx="3"/><line x1="8.5" y1="8" x2="8.5" y2="16"/>`)
	iconPanel      = newIcon(`<rect x="3" y="4.5" width="18" height="15" rx="3"/><line x1="16.5" y1="9" x2="16.5" y2="15"/>`)
	iconBack       = newIcon(`<polyline points="14.5 6 8.5 12 14.5 18"/>`)
	iconForward    = newIcon(`<polyline points="9.5 6 15.5 12 9.5 18"/>`)
	iconSearch     = newIcon(`<circle cx="11" cy="11" r="6.5"/><line x1="16" y1="16" x2="20" y2="20"/>`)
	iconNewChat    = newIcon(`<path d="M12 4H7a3 3 0 0 0-3 3v10a3 3 0 0 0 3 3h10a3 3 0 0 0 3-3v-5"/><path d="M18.4 3.6a1.9 1.9 0 0 1 2.7 2.7L13 14.4l-3.4.8.8-3.4z"/>`)
	iconReview     = newIcon(`<circle cx="6" cy="6" r="2.3"/><circle cx="6" cy="18" r="2.3"/><circle cx="18" cy="18" r="2.3"/><line x1="6" y1="8.3" x2="6" y2="15.7"/><path d="M18 15.7V9.500A3.500 3.500 0 0 0 14.500 6H12"/><polyline points="14.500 3.200 11.700 6 14.500 8.800"/>`)
	iconRefresh    = newIcon(`<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><polyline points="19.5 3.8 19.5 7.6 15.7 7.6"/>`)
	iconFolder     = newIcon(`<path d="M3.5 8a2.5 2.5 0 0 1 2.5-2.5h3l2 2h7A2.5 2.5 0 0 1 20.500 10v6.500a2.500 2.500 0 0 1-2.500 2.500H6a2.500 2.500 0 0 1-2.500-2.500z"/><line x1="3.500" y1="11" x2="20.500" y2="11"/>`)
	iconOpened     = newIcon(`<path d="M4 17V8a2.500 2.500 0 0 1 2.500-2.500h2.700l2 2h5.300A2.500 2.500 0 0 1 19 10v1"/><path d="M4 17.500 6.200 12.300A2 2 0 0 1 8 11h12.200a1 1 0 0 1 .9 1.400l-2.200 5.300a2 2 0 0 1-1.900 1.300H5.500a1.500 1.500 0 0 1-1.500-1.500z"/>`)
	iconChat       = newIcon(`<path d="M12 4a8 8 0 1 1-3.700 15.100L4.500 20l.9-3.700A8 8 0 0 1 12 4z"/>`)
	iconChanges    = newIcon(`<rect x="3.500" y="3.500" width="17" height="17" rx="4"/><path d="M12 7v5.500M9.250 9.750h5.500M9.250 15.750h5.500"/>`)
	iconSummary    = newIcon(`<circle cx="6.500" cy="7.500" r="2.500"/><circle cx="6.500" cy="16.500" r="2.500"/><path d="M13 7.500h7M13 16.500h7"/>`)
	iconBranch     = newIcon(`<circle cx="6.500" cy="6" r="2.300"/><circle cx="6.500" cy="18" r="2.300"/><circle cx="17.500" cy="6" r="2.300"/><path d="M6.500 8.300v7.400M17.500 8.300V9a3.500 3.500 0 0 1-3.500 3.500H6.500"/>`)
	iconSide       = newIcon(`<path d="M12 4a8 8 0 1 1-3.700 15.100L4.500 20l.9-3.700A8 8 0 0 1 12 4z"/><path d="M12 8.800v6.400M8.800 12h6.400"/>`)
	iconFilter     = newIcon(`<line x1="4" y1="7" x2="20" y2="7"/><line x1="7" y1="12" x2="17" y2="12"/><line x1="10" y1="17" x2="14" y2="17"/>`)
	iconTerminal   = newIcon(`<rect x="3" y="4" width="18" height="16" rx="4"/><path d="m7 9 3 3-3 3m6 0h4"/>`)
	iconComputer   = newIcon(`<rect x="4.500" y="5" width="15" height="11" rx="2.200"/><line x1="2.500" y1="19" x2="21.500" y2="19"/>`)
	iconAttach     = newIcon(`<path d="m9 13.5 6-6a2.1 2.1 0 0 1 3 3l-8 8a4.25 4.25 0 0 1-6-6l8.5-8.5a5 5 0 0 1 7 7L11 19.5"/>`)
	iconPlus       = newIcon(`<line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/>`)
	iconSend       = newIcon(`<line x1="12" y1="19" x2="12" y2="5"/><polyline points="6.500 10.500 12 5 17.500 10.500"/>`)
	iconStop       = newIcon(`<rect x="7" y="7" width="10" height="10" rx="2" fill="currentColor"/>`)
	iconCheck      = newIcon(`<polyline points="19 7 10 17 5 12"/>`)
	iconCopy       = newIcon(`<rect x="4" y="8" width="12" height="12" rx="3"/><path d="M8.500 5.500A2.500 2.500 0 0 1 11 4h6a3 3 0 0 1 3 3v6a2.500 2.500 0 0 1-1.500 2.300"/>`)
	iconPin        = newIcon(`<path d="M9 4h6l-1 6 3 3v2H7v-2l3-3z"/><line x1="12" y1="15" x2="12" y2="20"/>`)
	iconClose      = newIcon(`<line x1="6.500" y1="6.500" x2="17.500" y2="17.500"/><line x1="17.500" y1="6.500" x2="6.500" y2="17.500"/>`)
	iconQuestion   = newIcon(`<path d="M12 3.500a8.500 8.500 0 1 1-4 16L4 20.500l1-3.900A8.500 8.500 0 0 1 12 3.500z"/><path d="M9.700 9.600a2.400 2.400 0 1 1 3.500 2.200c-.8.400-1.200.900-1.200 1.700"/><circle cx="12" cy="16" r=".6" fill="currentColor"/>`)
	iconPencil     = newIcon(`<path d="M5 19l1-4L16.200 4.800a2.100 2.100 0 0 1 3 3L9 18z"/><line x1="14.500" y1="6.500" x2="17.500" y2="9.500"/>`)
	iconServer     = newIcon(`<rect x="4" y="4.500" width="16" height="6.500" rx="2"/><rect x="4" y="13" width="16" height="6.500" rx="2"/><line x1="7.500" y1="7.750" x2="7.600" y2="7.750"/><line x1="7.500" y1="16.250" x2="7.600" y2="16.250"/>`)
	iconSettings   = newIcon(`<circle cx="12" cy="12" r="3"/><path d="M12 3.500l1.600 2.300 2.700-.5.5 2.700 2.300 1.600-1.200 2.400 1.200 2.400-2.300 1.600-.5 2.700-2.700-.5L12 20.500l-1.600-2.300-2.700.5-.5-2.700-2.300-1.600L6.100 12 4.900 9.600l2.300-1.600.5-2.700 2.700.5z"/>`)
	iconAccount    = newIcon(`<circle cx="12" cy="12" r="8.500"/><circle cx="12" cy="10" r="2.700"/><path d="M6.800 18.200a6 6 0 0 1 10.400 0"/>`)
	iconUsage      = newIcon(`<path d="M5.600 18.500a8.500 8.500 0 1 1 12.800 0"/><line x1="12" y1="13" x2="15.500" y2="9"/>`)
	iconAppearance = newIcon(`<circle cx="12" cy="12" r="3.700"/><line x1="12" y1="3" x2="12" y2="5"/><line x1="12" y1="19" x2="12" y2="21"/><line x1="3" y1="12" x2="5" y2="12"/><line x1="19" y1="12" x2="21" y2="12"/><line x1="5.600" y1="5.600" x2="7" y2="7"/><line x1="17" y1="17" x2="18.400" y2="18.400"/><line x1="5.600" y1="18.400" x2="7" y2="17"/><line x1="17" y1="7" x2="18.400" y2="5.600"/>`)
	iconKeyboard   = newIcon(`<rect x="3" y="6" width="18" height="12" rx="2.500"/><line x1="7" y1="10" x2="7.100" y2="10"/><line x1="12" y1="10" x2="12.100" y2="10"/><line x1="17" y1="10" x2="17.100" y2="10"/><line x1="8" y1="14" x2="16" y2="14"/>`)
	iconArrowLeft  = newIcon(`<line x1="19" y1="12" x2="5" y2="12"/><polyline points="11 6 5 12 11 18"/>`)
	iconToday      = newIcon(`<rect x="4" y="5" width="16" height="15" rx="3"/><path d="M4 10h16M8.5 3v4M15.500 3v4"/>`)
	iconFeedback   = newIcon(`<path d="M7 4.500h10a3 3 0 0 1 3 3v6a3 3 0 0 1-3 3h-4.500L8 20v-3.500H7a3 3 0 0 1-3-3v-6a3 3 0 0 1 3-3z"/><line x1="12" y1="7.500" x2="12" y2="11"/><line x1="12" y1="13.500" x2="12.100" y2="13.500"/>`)
	iconClock      = newIcon(`<circle cx="12" cy="12" r="8.500"/><polyline points="12 7 12 12 15.500 14"/>`)
	iconDone       = newIcon(`<circle cx="12" cy="12" r="8.500"/><polyline points="8.500 12.200 11 14.700 15.500 9.500"/>`)
	iconFailed     = newIcon(`<circle cx="12" cy="12" r="8.500"/><line x1="9" y1="9" x2="15" y2="15"/><line x1="15" y1="9" x2="9" y2="15"/>`)
	iconStopped    = newIcon(`<circle cx="12" cy="12" r="8.500"/><line x1="8.500" y1="12" x2="15.500" y2="12"/>`)
	iconArchive    = newIcon(`<rect x="3.500" y="4.500" width="17" height="4.500" rx="1.500"/><path d="M5 9v8a2.500 2.500 0 0 0 2.500 2.500h9A2.500 2.500 0 0 0 19 17V9M10 13h4"/>`)
	iconMore       = newIcon(`<g stroke="none" fill="currentColor"><circle cx="5.500" cy="12" r="1.600"/><circle cx="12" cy="12" r="1.600"/><circle cx="18.500" cy="12" r="1.600"/></g>`)
	iconMark       = newIcon(`<g transform="scale(.5)" stroke="none" fill="currentColor"><path d="M21 9.85V13.8C18.52 16.48 17 20.06 17 24C17 27.94 18.52 31.52 21 34.2V38.15C19.44 38.7 17.75 39 16 39C7.72 39 1 32.28 1 24C1 15.72 7.72 9 16 9C17.75 9 19.44 9.3 21 9.85Z"/><path d="M31 24C31 20.06 29.48 16.48 27 13.8V9.85C28.56 9.3 30.25 9 32 9C40.28 9 47 15.72 47 24C47 32.28 40.28 39 32 39C30.25 39 28.56 38.7 27 38.15V34.2C29.48 31.52 31 27.94 31 24Z"/></g>`)
)

var symbols = map[*icon]string{
	iconSidebar:    "sidebar.left",
	iconPanel:      "sidebar.right",
	iconBack:       "chevron.left",
	iconForward:    "chevron.right",
	iconSearch:     "magnifyingglass",
	iconNewChat:    "square.and.pencil",
	iconRefresh:    "arrow.clockwise",
	iconFolder:     "folder",
	iconChat:       "bubble.left",
	iconSide:       "plus.bubble",
	iconFilter:     "line.3.horizontal.decrease",
	iconTerminal:   "terminal",
	iconAttach:     "paperclip",
	iconPlus:       "plus",
	iconSend:       "arrow.up",
	iconStop:       "stop.fill",
	iconCheck:      "checkmark",
	iconCopy:       "doc.on.doc",
	iconPin:        "pin",
	iconClose:      "xmark",
	iconQuestion:   "questionmark.circle",
	iconPencil:     "pencil",
	iconServer:     "server.rack",
	iconSettings:   "gearshape",
	iconAccount:    "person.crop.circle",
	iconUsage:      "chart.bar",
	iconAppearance: "circle.lefthalf.filled",
	iconKeyboard:   "keyboard",
	iconArrowLeft:  "arrow.left",
	iconBolt:       "bolt",
	iconToday:      "calendar",
	iconFeedback:   "exclamationmark.bubble",
	iconClock:      "clock",
	iconDone:       "checkmark.circle",
	iconFailed:     "xmark.circle",
	iconStopped:    "minus.circle",
	iconArchive:    "archivebox",
	iconMore:       "ellipsis",
}

func sfIcon(i *icon, color s.Color) ui.Element {
	name := symbols[i]
	return ui.Box().Draw(func(p *ui.Painter, r ui.Rect) {
		if name != "" {
			if img, ok := sfsymbols.Image(name, int(r.W*p.Scale()), p.Theme().Resolve(color), sfsymbols.Options{}); ok {
				p.Image(img, r, ui.Contain)
				return
			}
		}
		p.Icon(i.get(), r, color)
	})
}
