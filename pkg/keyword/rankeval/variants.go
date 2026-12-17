package rankeval

import (
	"fmt"
	"sort"
	"strings"

	"codesight/pkg/keyword"
)

// components are the named ranking alternatives, v0 being the plain ranking. A
// variant name is one component or several joined with "+", which are applied
// together: "v2+v4" removes stop words and demotes tests and docs.
var components = map[string]func(*keyword.RankOptions) error{
	"v0": func(*keyword.RankOptions) error { return nil },
	"v1": func(o *keyword.RankOptions) error { return setRewrite(o, keyword.RewriteStripLead) },
	"v2": func(o *keyword.RankOptions) error { return setRewrite(o, keyword.RewriteStopWords) },
	// v2de also removes German stop words.
	"v2de": func(o *keyword.RankOptions) error { return setRewrite(o, keyword.RewriteStopWordsDE) },
	"v3": func(o *keyword.RankOptions) error {
		o.CoverageFirst = true
		return nil
	},
	"v4": func(o *keyword.RankOptions) error {
		o.SourceDemotion = keyword.DefaultSourceDemotion
		return nil
	},
	"v5a": weights(5, 1, 3),
	"v5b": weights(10, 2, 10),
	"v5c": weights(3, 1, 1),
	// v6 also searches the prefix stems of natural-language words.
	"v6": func(o *keyword.RankOptions) error {
		o.StemPrefixes = true
		return nil
	},
}

func setRewrite(o *keyword.RankOptions, r keyword.QueryRewrite) error {
	if o.Rewrite != keyword.RewriteNone {
		return fmt.Errorf("two query rewrites in one variant")
	}
	o.Rewrite = r
	return nil
}

func weights(path, body, identifiers float64) func(*keyword.RankOptions) error {
	return func(o *keyword.RankOptions) error {
		if o.Weights != nil {
			return fmt.Errorf("two column weight settings in one variant")
		}
		o.Weights = &keyword.ColumnWeights{Path: path, Body: body, Identifiers: identifiers}
		return nil
	}
}

// DefaultVariant names the ranking Search uses when none is selected.
const DefaultVariant = "default"

// ParseVariant resolves a variant name such as "v0", "v2+v4" or "default".
func ParseVariant(name string) (keyword.RankOptions, error) {
	if name == DefaultVariant {
		return keyword.DefaultRank(), nil
	}
	var opts keyword.RankOptions
	for _, part := range strings.Split(name, "+") {
		apply, ok := components[strings.TrimSpace(part)]
		if !ok {
			return opts, fmt.Errorf("unknown variant %q (known: %s)", part, strings.Join(ComponentNames(), ", "))
		}
		if err := apply(&opts); err != nil {
			return opts, fmt.Errorf("variant %q: %w", name, err)
		}
	}
	return opts, nil
}

// ComponentNames lists the single variants in name order.
func ComponentNames() []string {
	names := make([]string, 0, len(components))
	for n := range components {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
