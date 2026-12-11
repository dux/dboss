package config

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// DevSuffix and ProdSuffix mark the session variants of a key: `listen: ":80"` next to
// `listen_dev: ":3000"` or `listen_prod: ":8080"` keeps every value in one file, and the
// session picks one at load time. A variant with no base key exists only in its session.
// PRSuffix marks the values of a PR copy (see PRProfile); every normal load drops them.
const (
	DevSuffix  = "_dev"
	ProdSuffix = "_prod"
	PRSuffix   = "_pr"
)

// profileSuffixes are every variant suffix; the inactive ones are dropped at load.
var profileSuffixes = []string{DevSuffix, ProdSuffix, PRSuffix}

// Dev reports whether this is a development session: the config dboss was pointed at is an app
// (it has procfile:), so one app is being run from its own folder rather than a host serving an
// apps directory. It is the one check every dev-only behavior reads.
func (c Config) Dev() bool { return c.App != nil }

// PRProfile reads an app file the way a PR copy sees it: `_prod` values over the base, then `_pr`
// values over both, every other variant dropped. It returns the resolved document, ready to be
// rewritten into the copy's own app file.
func PRProfile(data []byte) (map[string]any, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	applyProfile(&root, ProdSuffix, PRSuffix)
	document := map[string]any{}
	if len(root.Content) == 0 {
		return document, nil
	}
	if err := root.Content[0].Decode(&document); err != nil {
		return nil, err
	}
	return document, nil
}

// applyProfile resolves the variant suffixes across a whole document, before the schema check turns
// it into structs. Every `<key><active>` replaces `<key>` and creates it when it is absent; every
// other variant is dropped. active is DevSuffix in a dev session and ProdSuffix everywhere else, so
// an app file's dev values are never read on a host and its prod values never in a dev session.
// Several actives apply in order, so a later one wins. The value replaces the base outright, so a
// block override names the leaf key it changes rather than restating the block. It reports
// whether the tree changed.
func applyProfile(node *yaml.Node, active ...string) bool {
	changed := false
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range node.Content {
			changed = applyProfile(child, active...) || changed
		}
	case yaml.MappingNode:
		for _, child := range node.Content {
			changed = applyProfile(child, active...) || changed
		}
		for _, suffix := range active {
			changed = resolveProfile(node, suffix) || changed
		}
		changed = dropVariants(node) || changed
	}
	return changed
}

// resolveProfile applies one suffix to one mapping node; the variant pairs stay for dropVariants.
func resolveProfile(node *yaml.Node, active string) bool {
	overrides := []int{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if variantBase(node.Content[i].Value, active) != "" {
			overrides = append(overrides, i)
		}
	}
	if len(overrides) == 0 {
		return false
	}
	at := map[string]int{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		at[node.Content[i].Value] = i
	}
	for _, i := range overrides {
		base := variantBase(node.Content[i].Value, active)
		if j, ok := at[base]; ok {
			node.Content[j+1] = node.Content[i+1]
			continue
		}
		// No base key to override: rename the pair in place so it keeps its position.
		node.Content[i].Value = base
		at[base] = i
	}
	return true
}

// dropVariants removes every pair whose key still carries a profile suffix.
func dropVariants(node *yaml.Node) bool {
	changed := false
	kept := node.Content[:0]
	for i := 0; i+1 < len(node.Content); i += 2 {
		if isVariantKey(node.Content[i].Value) {
			changed = true
			continue
		}
		kept = append(kept, node.Content[i], node.Content[i+1])
	}
	node.Content = kept
	return changed
}

// variantBase is name without the active suffix, or "" when name does not carry it.
func variantBase(name, active string) string {
	if len(name) <= len(active) || !strings.HasSuffix(name, active) {
		return ""
	}
	return strings.TrimSuffix(name, active)
}

// isVariantKey reports whether name carries any profile suffix.
func isVariantKey(name string) bool {
	return variantOf(name) != ""
}

// variantOf is name without its profile suffix, or "" when it carries none.
func variantOf(name string) string {
	for _, suffix := range profileSuffixes {
		if base := variantBase(name, suffix); base != "" {
			return base
		}
	}
	return ""
}

// hasTopKey reports whether the document's root mapping has name, so dev mode can be read off the
// tree before it is decoded.
func hasTopKey(root *yaml.Node, name string) bool {
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return false
	}
	content := root.Content[0].Content
	for i := 0; i+1 < len(content); i += 2 {
		if content[i].Value == name {
			return true
		}
	}
	return false
}
