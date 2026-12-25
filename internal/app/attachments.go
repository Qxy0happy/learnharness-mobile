package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/attachments"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/platform"
)

// PickAttachments opens the platform file picker, imports each selected
// source independently into the app-private attachments area, appends usable
// metadata to the Session record and emits state_changed.
func (s *Service) PickAttachments(sessionID string) (domain.AttachmentImportResult, error) {
	empty := domain.AttachmentImportResult{Groups: []domain.AttachmentImportGroup{}}

	s.mu.Lock()
	_, loadErr := s.sessions.Load(sessionID)
	s.mu.Unlock()
	if loadErr != nil {
		return domain.AttachmentImportResult{}, loadErr
	}

	paths, pickErr := s.ports.PickFiles(context.Background())
	if pickErr != nil {
		if errors.Is(pickErr, context.Canceled) || errors.Is(pickErr, context.DeadlineExceeded) {
			return empty, nil
		}
		return domain.AttachmentImportResult{}, domain.NewError(domain.CodeAttachmentError, "Could not open the file picker. Try again.")
	}
	if len(paths) == 0 {
		return empty, nil
	}

	outcomes := attachments.ImportSelected(paths, s.attRoot, s.now())
	platform.CleanupPicked(paths)
	result := domain.AttachmentImportResult{Groups: make([]domain.AttachmentImportGroup, 0, len(outcomes))}
	imported := make([]domain.Attachment, 0, len(outcomes))
	for _, outcome := range outcomes {
		group := domain.AttachmentImportGroup{Source: sourceLabel(outcome.Source)}
		if outcome.Err != nil {
			group.Error = sanitizeImportError(outcome.Source, outcome.Err)
			result.Groups = append(result.Groups, group)
			continue
		}
		files := make([]domain.Attachment, 0, len(outcome.Outcome.Files))
		for _, file := range outcome.Outcome.Files {
			files = append(files, domain.Attachment{
				ID:          file.ID,
				DisplayName: file.DisplayName,
				RelPath:     file.RelPath,
				Kind:        file.Kind,
				Readable:    file.Readable,
				Bytes:       file.Bytes,
				Preview:     file.Preview,
			})
		}
		group.Files = files
		imported = append(imported, files...)
		result.Groups = append(result.Groups, group)
	}

	cleanupOutcomes := func() {
		for _, outcome := range outcomes {
			if outcome.Err == nil && outcome.Outcome.Dir != "" {
				_ = attachments.DeleteAttachment(s.attRoot, outcome.Outcome.Dir)
			}
		}
	}
	if len(imported) == 0 {
		cleanupOutcomes()
		return result, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	err := s.sessions.Update(sessionID, func(record *domain.ChatRecord) error {
		record.Attachments = append(record.Attachments, imported...)
		record.UpdatedAt = domain.FormatTimestamp(now)
		return nil
	})
	if err != nil {
		cleanupOutcomes()
		return domain.AttachmentImportResult{}, err
	}
	s.emitLocked(domain.SessionEvent{SessionID: sessionID, Type: domain.EventStateChanged})
	return result, nil
}

func sourceLabel(src string) string {
	base := filepath.Base(strings.TrimSpace(src))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "Selected file"
	}
	return base
}

func sanitizeImportError(src string, err error) string {
	if err == nil {
		return "could not import this file"
	}
	message := strings.TrimSpace(err.Error())
	if message == "" {
		return "could not import this file"
	}
	if trimmed := strings.TrimSpace(src); trimmed != "" {
		message = strings.ReplaceAll(message, trimmed, sourceLabel(src))
	}
	return message
}
