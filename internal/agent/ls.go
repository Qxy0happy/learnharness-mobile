package agent

// LSSpec is the exact ls tool spec (schema and description) from note 02 §3.3.
func LSSpec() ToolSpec {
	return ToolSpec{
		Name:  "ls",
		Label: "ls",
		Description: "List directory contents, or list the allowed folder paths when restriction is enabled and no path is supplied. " +
			"Inspect a listed folder by supplying its path. Returns entries sorted alphabetically, with '/' suffix for directories. " +
			"Includes dotfiles. Output is truncated to 500 entries or 50.0KB (whichever is hit first).",
		Parameters: Object([]Prop{
			PropOf("path", String("Directory to list. Default: home when unrestricted, the allowed folder paths when restricted. Explicit relative paths are home-relative.")),
			PropOf("limit", Int(1, "Maximum number of entries to return (default: 500)")),
		}, nil, ""),
	}
}
