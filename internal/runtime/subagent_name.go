package runtime

import "hash/fnv"

// subagentName is a friendly name such as "quiet-otter" for a delegate. It is
// derived from its ID, so it needs no storage and never changes. It is a label,
// not an identifier: two delegates can share one. Changing the lists renames
// saved delegates.
func subagentName(id string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	n := h.Sum64()
	adjectives, animals := uint64(len(nameAdjectives)), uint64(len(nameAnimals))
	return nameAdjectives[n%adjectives] + "-" + nameAnimals[n/adjectives%animals]
}

var nameAdjectives = [...]string{
	"agile", "amber", "bold", "brave", "breezy", "bright", "brisk", "calm",
	"candid", "cheerful", "clever", "cosmic", "cozy", "crisp", "curious", "daring",
	"dapper", "eager", "earnest", "fearless", "fluffy", "gentle", "gleeful", "golden",
	"happy", "hardy", "honest", "humble", "jolly", "keen", "kind", "lively",
	"lucid", "lucky", "mellow", "merry", "mighty", "nimble", "noble", "patient",
	"peppy", "playful", "plucky", "polite", "proud", "quick", "quiet", "quirky",
	"radiant", "serene", "sleek", "snappy", "sparkly", "spry", "steady", "sunny",
	"swift", "tidy", "upbeat", "vivid", "warm", "witty", "zany", "zesty",
}

var nameAnimals = [...]string{
	"alpaca", "badger", "beaver", "bison", "capybara", "cheetah", "chinchilla", "cougar",
	"crane", "dolphin", "falcon", "ferret", "finch", "fox", "gazelle", "gecko",
	"gibbon", "hare", "hedgehog", "heron", "ibex", "iguana", "jackdaw", "jaguar",
	"kestrel", "kingfisher", "kiwi", "koala", "lemur", "leopard", "llama", "lynx",
	"magpie", "manatee", "marmot", "marten", "meerkat", "narwhal", "newt", "ocelot",
	"octopus", "orca", "osprey", "otter", "owl", "panda", "pangolin", "pelican",
	"penguin", "platypus", "puffin", "quokka", "rabbit", "raccoon", "raven", "robin",
	"seal", "sparrow", "squirrel", "tapir", "toucan", "turtle", "walrus", "wombat",
}
