package inference

import "github.com/cheetahbyte/soma/pkg/soma"

type ContextBreakdown struct {
	User, Assistant, Calls, Results, Images int
	Masked, MaskedBytes                     int
}

func BreakdownContext(prior []Turn) (ContextBreakdown, error) {
	win := newWindow(0)
	var msgs []soma.Message
	for _, t := range prior {
		var err error
		if msgs, err = appendTurn(msgs, t, win); err != nil {
			return ContextBreakdown{}, err
		}
	}
	var out ContextBreakdown
	for _, m := range msgs {
		for _, b := range m.Blocks {
			switch {
			case b.Type == soma.BlockImage:
				out.Images += imageContextBytes
			case b.Type == soma.BlockToolCall:
				out.Calls += len(b.Text) + len(b.Args)
			case m.Role == soma.RoleTool:
				out.Results += len(b.Text)
			case m.Role == soma.RoleAssistant:
				out.Assistant += len(b.Text)
			default:
				out.User += len(b.Text)
			}
		}
	}
	for _, s := range win.slots {
		if s.masked {
			out.Masked++
			out.MaskedBytes += len(s.original)
		}
	}
	return out, nil
}
