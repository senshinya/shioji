package attachments

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"shioji/internal/domain"
	"unicode/utf8"
)

// DescribeInlineReference validates and describes UTF-8 inline reference
// payloads for QuotedExcerptResource and SessionReferenceResource.
func DescribeInlineReference(kind, name string, data []byte) (domain.Attachment, error) {
	var a domain.Attachment
	if kind != domain.QuotedExcerptResource && kind != domain.SessionReferenceResource {
		return a, errors.New("invalid inline reference kind")
	}
	if len(data) == 0 || len(data) > 128<<10 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return a, errors.New("引用内容无效或超过 128 KiB")
	}
	a, err := Describe(name, []byte("ref"))
	if err != nil {
		return a, err
	}
	hash := sha256.Sum256(data)
	a.Kind = kind
	a.MIME = "text/plain"
	a.Size = int64(len(data))
	a.SHA256 = hex.EncodeToString(hash[:])
	return a, nil
}

// SaveInlineReference stages an inline reference payload locally in the
// repository's staging workspace so it can be uploaded or previewed.
func (r *Repository) SaveInlineReference(kind, name, sourcePath string, data []byte) (domain.Attachment, error) {
	return r.SaveInlineReferenceForWorkspace(StagingWorkspace, kind, name, sourcePath, data)
}

// SaveInlineReferenceForWorkspace persists an inline reference directly under
// a specific workspace on the owning worker.
func (r *Repository) SaveInlineReferenceForWorkspace(workspace, kind, name, sourcePath string, data []byte) (domain.Attachment, error) {
	a, err := DescribeInlineReference(kind, name, data)
	if err != nil {
		return domain.Attachment{}, err
	}
	a.SourcePath = sourcePath
	for offset := int64(0); offset < a.Size; offset += ChunkSize {
		end := min(offset+ChunkSize, a.Size)
		if _, err := r.Put(workspace, a, offset, data[offset:end]); err != nil {
			return domain.Attachment{}, err
		}
	}
	return a, nil
}
