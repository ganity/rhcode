package core

import (
	"encoding/base64"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// AttachmentKind identifies the kind of user-provided attachment.
type AttachmentKind string

const (
	AttachmentImage AttachmentKind = "image"
	AttachmentFile  AttachmentKind = "file"
)

var attachmentUnsafeChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// Attachment is a binary payload provided alongside a prompt.
type Attachment struct {
	Kind     AttachmentKind
	Name     string
	MIMEType string
	Data     []byte
}

// AttachmentPayload is a JSON-safe representation for API input.
type AttachmentPayload struct {
	Kind     AttachmentKind `json:"kind"`
	Name     string         `json:"name"`
	MIMEType string         `json:"mime_type,omitempty"`
	Data     string         `json:"data"`
}

func (a Attachment) IsImage() bool {
	return a.Kind == AttachmentImage
}

func (a Attachment) IsFile() bool {
	return a.Kind == AttachmentFile
}

func (a Attachment) SafeName(index int) string {
	name := strings.TrimSpace(filepath.Base(a.Name))
	if name == "." || name == string(filepath.Separator) {
		name = ""
	}
	name = attachmentUnsafeChars.ReplaceAllString(name, "_")
	name = strings.Trim(name, "._-")
	if name != "" {
		return name
	}
	switch a.Kind {
	case AttachmentImage:
		return fmt.Sprintf("image-%d", index)
	default:
		return fmt.Sprintf("file-%d", index)
	}
}

func (p AttachmentPayload) Decode() (Attachment, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(p.Data))
	if err != nil {
		return Attachment{}, fmt.Errorf("decode attachment %q: %w", p.Name, err)
	}
	return Attachment{
		Kind:     p.Kind,
		Name:     p.Name,
		MIMEType: p.MIMEType,
		Data:     data,
	}, nil
}

func EncodeAttachmentPayload(a Attachment) AttachmentPayload {
	return AttachmentPayload{
		Kind:     a.Kind,
		Name:     a.Name,
		MIMEType: a.MIMEType,
		Data:     base64.StdEncoding.EncodeToString(a.Data),
	}
}
