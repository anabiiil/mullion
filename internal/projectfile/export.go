package projectfile

import (
	"bytes"
	"fmt"

	"go.yaml.in/yaml/v3"
)

// Marshal writes the file as readable YAML in the documented key order,
// leaving out what is not set. Versions are quoted so that "8.10" is not
// read back as 8.1. A file that would not pass Validate is refused, so
// Marshal never writes something Parse rejects.
func (f *File) Marshal() ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	root := &yaml.Node{Kind: yaml.MappingNode}
	add := func(key string, v *yaml.Node) {
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
	}
	str := func(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }
	quoted := func(s string) *yaml.Node {
		n := str(s)
		n.Style = yaml.DoubleQuotedStyle
		return n
	}
	boolean := func(b bool) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprint(b)}
	}
	number := func(i int) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(i)}
	}
	mapping := func() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode} }
	put := func(m *yaml.Node, key string, v *yaml.Node) {
		m.Content = append(m.Content, str(key), v)
	}
	list := func(items []string, flow bool, wild bool) *yaml.Node {
		n := &yaml.Node{Kind: yaml.SequenceNode}
		if flow {
			n.Style = yaml.FlowStyle
		}
		for _, s := range items {
			if wild && s == "*" {
				n.Content = append(n.Content, quoted(s))
			} else {
				n.Content = append(n.Content, str(s))
			}
		}
		return n
	}

	add("version", number(f.Version))
	if f.Name != "" {
		add("name", str(f.Name))
	}
	if f.Type != "" {
		add("type", str(f.Type))
	}
	if f.PHP != "" {
		add("php", quoted(f.PHP))
	}
	if f.Node != "" {
		add("node", quoted(f.Node))
	}
	if f.Server != "" {
		add("server", str(f.Server))
	}
	if o := f.Octane; o != nil {
		m := mapping()
		if o.Workers != 0 {
			put(m, "workers", number(o.Workers))
		}
		if o.Watch != nil {
			put(m, "watch", boolean(*o.Watch))
		}
		if len(m.Content) == 0 {
			m.Style = yaml.FlowStyle
		}
		add("octane", m)
	}
	if f.HTTPS != nil {
		add("https", boolean(*f.HTTPS))
	}
	if len(f.Domains) > 0 {
		add("domains", list(f.Domains, true, true))
	}
	if f.BuildDir != "" {
		add("build_dir", str(f.BuildDir))
	}
	if db := f.Database; db != nil {
		m := mapping()
		put(m, "engine", str(db.Engine))
		if db.Version != "" {
			put(m, "version", quoted(db.Version))
		}
		if db.Name != "" {
			put(m, "name", str(db.Name))
		}
		add("database", m)
	}
	if len(f.Services) > 0 {
		add("services", list(f.Services, true, false))
	}
	if len(f.Workers) > 0 {
		seq := &yaml.Node{Kind: yaml.SequenceNode}
		for _, w := range f.Workers {
			m := mapping()
			put(m, "name", str(w.Name))
			put(m, "command", str(w.Command))
			if w.AutoStart {
				put(m, "autostart", boolean(true))
			}
			seq.Content = append(seq.Content, m)
		}
		add("workers", seq)
	}
	if len(f.Setup) > 0 {
		add("setup", list(f.Setup, false, false))
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, fmt.Errorf("writing the project file: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("writing the project file: %w", err)
	}
	return buf.Bytes(), nil
}
