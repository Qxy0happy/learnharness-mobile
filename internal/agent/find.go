package agent

// FindSpec is the exact find tool spec (schema and description) from note 02 §3.4.
func FindSpec() ToolSpec {
	return ToolSpec{
		Name:  "find",
		Label: "find",
		Description: "Search for files by glob pattern. Returns paths relative to an explicit search directory, or absolute paths when searching the allowed folders by default. " +
			"Use ls without a path to discover allowed roots. Ignores node_modules, .git, and Library directories, and skips known sensitive locations " +
			"(including agent transcripts, credential stores and browser profiles), plus .env/.env.* files. " +
			"Output is truncated to 1000 total results or 50.0KB (whichever is hit first).",
		Parameters: Object([]Prop{
			PropOf("pattern", StringMin(1, "Glob pattern, e.g. '*.ts', '**/*.json', or 'src/**/*.spec.ts'; matched relative to each search root")),
			PropOf("path", String("Directory to search. Default: home when unrestricted, all allowed folders when restricted. Explicit relative paths are home-relative.")),
			PropOf("limit", Int(1, "Maximum total results across all roots (default: 1000)")),
		}, []string{"pattern"}, ""),
	}
}
