package spike

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/ledongthuc/pdf"
)

// ExtractPDFText extracts text from a PDF, capped at maxBytes of output. A
// malformed PDF that makes the parser panic is converted into an error.
func ExtractPDFText(path string, maxBytes int) (text string, truncated bool, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			text = ""
			truncated = false
			err = fmt.Errorf("PDF parser panic: %v", recovered)
		}
	}()

	f, reader, err := pdf.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()

	plain, err := reader.GetPlainText()
	if err != nil {
		return "", false, err
	}

	var buf bytes.Buffer
	limit := int64(maxBytes)
	copied, err := io.Copy(&buf, io.LimitReader(plain, limit+1))
	if err != nil {
		return "", false, err
	}
	truncated = copied > limit
	if truncated {
		buf.Truncate(maxBytes)
	}
	return strings.ToValidUTF8(buf.String(), "\uFFFD"), truncated, nil
}
