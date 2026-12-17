package rankeval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Split names the part of a case file a case belongs to.
const (
	SplitTune    = "tune"
	SplitHeldout = "heldout"
	SplitAll     = "all"
)

// Case is one query with the files that answer it.
type Case struct {
	ID       string   `json:"id"`
	Query    string   `json:"query"`
	Expected []string `json:"expected"` // worktree-relative, slash-separated; any one counts
	Kind     string   `json:"kind,omitempty"`
	Split    string   `json:"split"`
}

type caseFile struct {
	Cases []Case `json:"cases"`
}

// LoadCases reads a case file.
func LoadCases(file string) ([]Case, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read cases: %w", err)
	}
	var f caseFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse cases %s: %w", file, err)
	}
	seen := make(map[string]struct{}, len(f.Cases))
	for i, c := range f.Cases {
		switch {
		case c.ID == "" || strings.TrimSpace(c.Query) == "" || len(c.Expected) == 0:
			return nil, fmt.Errorf("case %d needs an id, a query and expected files", i)
		case c.Split != SplitTune && c.Split != SplitHeldout:
			return nil, fmt.Errorf("case %s: split must be %q or %q", c.ID, SplitTune, SplitHeldout)
		}
		if _, dup := seen[c.ID]; dup {
			return nil, fmt.Errorf("duplicate case id %s", c.ID)
		}
		seen[c.ID] = struct{}{}
	}
	return f.Cases, nil
}

// Select returns the cases of one split, or all of them.
func Select(cases []Case, split string) ([]Case, error) {
	switch split {
	case SplitAll:
		return cases, nil
	case SplitTune, SplitHeldout:
		var out []Case
		for _, c := range cases {
			if c.Split == split {
				out = append(out, c)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown split %q", split)
}

// CheckExpected fails when an expected file does not exist under root, which
// means the case file belongs to another tree.
func CheckExpected(root string, cases []Case) error {
	for _, c := range cases {
		for _, e := range c.Expected {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(e))); err != nil {
				return fmt.Errorf("case %s: expected file is not under the root: %w", c.ID, err)
			}
		}
	}
	return nil
}
