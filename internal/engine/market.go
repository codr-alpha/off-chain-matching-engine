package engine

import (
	"fmt"
	"strings"
)

// Market holds the base and quote asset identifiers for a trading pair.
type Market struct {
	Base  string
	Quote string
}

// parseMarket splits a "BASE-QUOTE" string into a Market.
func parseMarket(name string) (Market, error) {
	parts := strings.SplitN(name, "-", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Market{}, fmt.Errorf("invalid market format %q: expected BASE-QUOTE", name)
	}
	return Market{Base: parts[0], Quote: parts[1]}, nil
}
