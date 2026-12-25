package agent

// GrepSpec is the exact grep tool spec (schema and description) from note 02 §3.5.
func GrepSpec() ToolSpec {
	return ToolSpec{
		Name:  "grep",
		Label: "grep",
		Description: "Search file contents for a pattern. Returns matching lines with file paths and line numbers; default searches of allowed folders use absolute paths. " +
			"Use ls without a path to discover allowed roots. Ignores node_modules, .git, and Library directories, and skips known sensitive locations " +
			"(e.g. ~/.ssh, ~/.aws, ~/.claude, browser profiles and LearnHarness credential stores), plus .env/.env.* files. " +
			"Output is truncated to 100 matches or 50.0KB (whichever is hit first). Long lines are truncated to 500 chars.",
		Parameters: Object([]Prop{
			PropOf("pattern", StringMin(1, "Search pattern (regex or literal string)")),
			PropOf("path", String("Directory or file to search. Default: home when unrestricted, all allowed folders when restricted. Explicit relative paths are home-relative.")),
			PropOf("glob", String("Filter files by glob pattern, e.g. '*.ts' or '**/*.spec.ts'")),
			PropOf("ignoreCase", Bool("Case-insensitive search (default: false)")),
			PropOf("literal", Bool("Treat pattern as literal string instead of regex (default: false)")),
			PropOf("context", Int(0, "Number of lines to show before and after each match (default: 0)")),
			PropOf("limit", Int(1, "Maximum number of matches to return (default: 100)")),
		}, []string{"pattern"}, ""),
	}
}
