package subagent

import (
	"hash/fnv"
	"strings"
)

// defaultNicknames are used when the agentNames setting names none.
var defaultNicknames = []string{
	"Mochi", "Bolt", "Pixel", "Nori", "Waffle", "Comet", "Biscuit", "Fig",
	"Pesto", "Otter", "Maple", "Ziggy", "Pickle", "Juno", "Tofu", "Sprout",
	"Basil", "Echo", "Miso", "Pebble", "Rocket", "Kiwi", "Moss", "Nacho",
	"Olive", "Puffin", "Quill", "Rune", "Sable", "Truffle", "Yuzu", "Wren",
}

// defaultAdjectives keep built-in combinations short enough for the name column.
var defaultAdjectives = []string{
	"Amber", "Bold", "Brave", "Brisk", "Bright", "Calm", "Clear", "Clever",
	"Cool", "Coral", "Cosmic", "Cozy", "Daring", "Deft", "Eager", "Fair",
	"Fancy", "Fast", "Fleet", "Fond", "Fresh", "Gentle", "Glad", "Golden",
	"Grand", "Green", "Happy", "Humble", "Icy", "Jolly", "Keen", "Kind",
	"Light", "Lively", "Lucky", "Lunar", "Mellow", "Merry", "Minty", "Neat",
	"Nimble", "Noble", "Peppy", "Plucky", "Proud", "Quick", "Quiet", "Rapid",
	"Rosy", "Royal", "Rustic", "Shiny", "Silent", "Silver", "Smart", "Snug",
	"Soft", "Solar", "Spry", "Steady", "Sunny", "Swift", "Warm", "Wise",
}

// Nickname is the name the child with this ID is shown under in the strip,
// the agents view, and the parent's tool results: one of names, or a built-in
// adjective and bot name when names holds no usable entry. It depends on the
// ID and the lists only, so a resumed child keeps it; collisions remain possible.
func Nickname(names []string, id string) string {
	var usable []string
	for _, n := range names {
		if n = strings.Join(strings.Fields(n), " "); n != "" {
			usable = append(usable, n)
		}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	n := uint64(h.Sum32())
	if len(usable) > 0 {
		return usable[n%uint64(len(usable))]
	}
	base := n % uint64(len(defaultNicknames))
	adjective := n / uint64(len(defaultNicknames)) % uint64(len(defaultAdjectives))
	return defaultAdjectives[adjective] + " " + defaultNicknames[base]
}

func (m *Manager) nick(id string) string {
	if m.o.Config == nil {
		return Nickname(nil, id)
	}
	return Nickname(m.o.Config.Settings.AgentNames, id)
}
