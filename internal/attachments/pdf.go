package attachments

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/ledongthuc/pdf"
)

// ExtractPDFText extracts the complete text of a PDF. A malformed PDF that
// makes the parser panic is converted into an error instead of crashing.
func ExtractPDFText(path string) (string, error) {
	text, _, err := ExtractPDFTextLimited(path, 0)
	return text, err
}

// ExtractPDFTextLimited extracts text from a PDF, stopping after at most
// maxBytes bytes of UTF-8 output. A maxBytes <= 0 extracts the full text.
func ExtractPDFTextLimited(path string, maxBytes int) (text string, truncated bool, err error) {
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

	if maxBytes <= 0 {
		data, err := io.ReadAll(plain)
		if err != nil {
			return "", false, err
		}
		return normalizePDFText(string(data)), false, nil
	}

	limit := int64(maxBytes)
	var buf bytes.Buffer
	copied, err := io.Copy(&buf, io.LimitReader(plain, limit+1))
	if err != nil {
		return "", false, err
	}
	truncated = copied > limit
	if truncated {
		buf.Truncate(maxBytes)
	}
	text = buf.String()
	if truncated {
		text = TruncateUTF8Bytes(text, maxBytes)
	}
	return normalizePDFText(text), truncated, nil
}

func normalizePDFText(s string) string {
	return strings.TrimSpace(strings.ToValidUTF8(s, "\uFFFD"))
}
