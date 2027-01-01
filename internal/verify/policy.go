package verify

import (
	"fmt"

	"github.com/BurntSushi/toml"

	"github.com/fewerparts/distroless/internal/inventory"
)

type Budget struct {
	BaselineCompressed   int64 `toml:"baseline_compressed" json:"baseline_compressed"`
	BaselineUncompressed int64 `toml:"baseline_uncompressed" json:"baseline_uncompressed"`
	MaxCompressed        int64 `toml:"max_compressed" json:"max_compressed"`
	MaxUncompressed      int64 `toml:"max_uncompressed" json:"max_uncompressed"`
}

func Budgets(path string) (map[string]Budget, error) {
	var policy map[string]Budget
	meta, err := toml.DecodeFile(path, &policy)
	if err != nil {
		return nil, err
	}
	if len(meta.Undecoded()) != 0 || len(policy) != 2 {
		return nil, fmt.Errorf("%s: expected only amd64 and arm64 size budgets, unknown fields %v", path, meta.Undecoded())
	}
	for _, arch := range []string{"amd64", "arm64"} {
		b := policy[arch]
		if b.BaselineCompressed <= 0 || b.BaselineUncompressed <= 0 || b.MaxCompressed < b.BaselineCompressed || b.MaxUncompressed < b.BaselineUncompressed {
			return nil, fmt.Errorf("%s: missing or invalid linux/%s size budget %+v", path, arch, b)
		}
	}
	return policy, nil
}

func (b Budget) Check(s inventory.Stats) error {
	if s.Compressed <= 0 || s.Uncompressed <= 0 || s.Compressed > b.MaxCompressed || s.Uncompressed > b.MaxUncompressed {
		return fmt.Errorf("expected at most %d compressed / %d uncompressed bytes, got %d / %d", b.MaxCompressed, b.MaxUncompressed, s.Compressed, s.Uncompressed)
	}
	return nil
}
