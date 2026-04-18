package runtime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/user/rhcode/internal/core"
)

// MaterializedAttachment represents an attachment written to local disk for CLI use.
type MaterializedAttachment struct {
	core.Attachment
	Path string
}

func MaterializeAttachments(workDir, sessionID string, attachments []core.Attachment) ([]MaterializedAttachment, error) {
	if len(attachments) == 0 {
		return nil, nil
	}

	baseDir := filepath.Join(workDir, ".rhcode", "attachments", sessionID)
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("create attachment dir: %w", err)
	}

	materialized := make([]MaterializedAttachment, 0, len(attachments))
	for i, attachment := range attachments {
		path := filepath.Join(baseDir, attachment.SafeName(i+1))
		if err := os.WriteFile(path, attachment.Data, 0o600); err != nil {
			return nil, fmt.Errorf("write attachment %q: %w", attachment.Name, err)
		}
		materialized = append(materialized, MaterializedAttachment{
			Attachment: attachment,
			Path:       path,
		})
	}
	return materialized, nil
}

func AppendFileAttachmentContext(prompt string, attachments []MaterializedAttachment) string {
	files := make([]string, 0, len(attachments))
	for _, attachment := range attachments {
		if attachment.IsFile() {
			files = append(files, attachment.Path)
		}
	}
	if len(files) == 0 {
		return prompt
	}

	suffix := "Attached local files for this request:\n- " + strings.Join(files, "\n- ")
	if strings.TrimSpace(prompt) == "" {
		return suffix
	}
	return prompt + "\n\n" + suffix
}
