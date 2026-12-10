package config

import (
	"bytes"

	"github.com/pelletier/go-toml/v2"
)

func RenderTOML(c Config) ([]byte, error) {
	c.TUI.MarkdownView = c.TUI.EffectiveMarkdownView()
	data, err := toml.Marshal(c)
	if err != nil {
		return nil, err
	}
	lines := bytes.Split(data, []byte("\n"))
	for i, line := range lines {
		if bytes.HasPrefix(line, []byte("markdown_formatting = ")) {
			lines[i] = append(bytes.Clone(line), " # (deprecated; use tui.markdown_view)"...)
			break
		}
	}
	return bytes.Join(lines, []byte("\n")), nil
}
