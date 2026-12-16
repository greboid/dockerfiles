package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"
)

// overrideFile is written next to the recipe so relative paths still resolve.
const overrideFile = ".melange-build.yaml"

// overrides change a recipe before it is built, for example to build a
// branch head in place of the released tag.
type overrides struct {
	version    string
	repository string
	branch     string
	commit     string
}

func (ov overrides) any() bool { return ov != overrides{} }

func (ov overrides) checkout() bool { return ov.repository != "" || ov.branch != "" || ov.commit != "" }

// writeOverrides writes the overridden recipe next to config and returns its
// path.
func writeOverrides(config string, ov overrides) (string, error) {
	data, err := os.ReadFile(config)
	if err != nil {
		return "", err
	}
	if data, err = applyOverrides(data, ov); err != nil {
		return "", fmt.Errorf("%s: %w", config, err)
	}
	out := filepath.Join(filepath.Dir(config), overrideFile)
	return out, os.WriteFile(out, data, 0o644)
}

// applyOverrides sets package.version (resetting package.epoch to 0) and
// changes the recipe's git-checkout step: repository, branch in place of
// tag, and expected-commit.
func applyOverrides(data []byte, ov overrides) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if ov.version != "" {
		pkg := lookup(&doc, "package")
		if pkg == nil || pkg.Kind != yaml.MappingNode {
			return nil, errors.New("no package section")
		}
		set(pkg, "version", ov.version)
		setTagged(pkg, "epoch", "0", "!!int")
	}
	if ov.checkout() {
		with, err := checkoutStep(lookup(&doc, "pipeline"))
		if err != nil {
			return nil, err
		}
		if ov.repository != "" {
			set(with, "repository", ov.repository)
		}
		if ov.branch != "" {
			remove(with, "tag")
			set(with, "branch", ov.branch)
		}
		if ov.commit != "" {
			set(with, "expected-commit", ov.commit)
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}

// checkoutStep returns the with: block of the main pipeline's git-checkout
// step: the one whose tag uses the package version, else the only one.
func checkoutStep(pipeline *yaml.Node) (*yaml.Node, error) {
	if pipeline == nil || pipeline.Kind != yaml.SequenceNode {
		return nil, errors.New("no pipeline")
	}
	var all, templated []*yaml.Node
	for _, step := range pipeline.Content {
		if uses := lookup(step, "uses"); uses == nil || uses.Value != "git-checkout" {
			continue
		}
		with := lookup(step, "with")
		if with == nil || with.Kind != yaml.MappingNode {
			return nil, errors.New("a git-checkout step has no with: block")
		}
		all = append(all, with)
		if tag := lookup(with, "tag"); tag != nil && strings.Contains(tag.Value, "package.version") {
			templated = append(templated, with)
		}
	}
	switch {
	case len(templated) == 1:
		return templated[0], nil
	case len(templated) == 0 && len(all) == 1:
		return all[0], nil
	case len(all) == 0:
		return nil, errors.New("no git-checkout step to override")
	default:
		return nil, fmt.Errorf("%d git-checkout steps and no single one tagged with the package version", len(all))
	}
}

// lookup returns the value of key in a mapping node, or nil.
func lookup(n *yaml.Node, key string) *yaml.Node {
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		n = n.Content[0]
	}
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// set replaces or appends key in a mapping node with a string value.
func set(m *yaml.Node, key, value string) { setTagged(m, key, value, "!!str") }

func setTagged(m *yaml.Node, key, value, tag string) {
	if v := lookup(m, key); v != nil {
		*v = yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}
		return
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value})
}

func remove(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}
