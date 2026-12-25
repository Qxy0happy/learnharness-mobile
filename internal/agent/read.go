package agent

// ReadSpec is the exact read tool spec (schema and description) from note 02 §3.2.
func ReadSpec() ToolSpec {
	return ToolSpec{
		Name:  "read",
		Label: "read",
		Description: "Read the contents of a file. Supports text files and images (jpg, png, gif, webp, bmp). Images are sent as attachments. " +
			"For text files, output is truncated to 2000 lines or 50.0KB (whichever is hit first). Use offset/limit for large files. " +
			"When you need the full file, continue with offset until complete. File access settings and protected-location denials apply; " +
			"use ls without a path to discover allowed folders when restricted.",
		Parameters: Object([]Prop{
			PropOf("path", StringMin(1, "Path to the file to read (relative or absolute)")),
			PropOf("offset", Int(1, "Line number to start reading from (1-indexed)")),
			PropOf("limit", Int(1, "Maximum number of lines to read")),
		}, []string{"path"}, ""),
	}
}
