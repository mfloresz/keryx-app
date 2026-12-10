package store

import (
	"io"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
)

// AttachmentInfo is the public metadata of a stored attachment.
type AttachmentInfo struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	MediaType string `json:"mediaType"`
	Size      int64  `json:"size"`
}

// SaveAttachment stores a single file in the attachments collection,
// linked to the given chat and owned by the given user. converted, when
// non-empty, is the Markdown conversion of the document stored alongside
// the original blob and used only as LLM context.
func (s *Store) SaveAttachment(chatID, ownerID, filename, mediaType string, data []byte, convertedName string, converted []byte) (*AttachmentInfo, error) {
	collection, err := s.App.FindCollectionByNameOrId(AttachmentsCollection)
	if err != nil {
		return nil, err
	}

	file, err := filesystem.NewFileFromBytes(data, filename)
	if err != nil {
		return nil, err
	}

	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("chat", chatID)
	record.Set("filename", filename)
	record.Set("media_type", mediaType)
	record.Set("size", len(data))
	record.Set("file", file)

	if len(converted) > 0 {
		convertedFile, err := filesystem.NewFileFromBytes(converted, convertedName)
		if err != nil {
			return nil, err
		}
		record.Set("converted_file", convertedFile)
	}

	if err := s.App.Save(record); err != nil {
		return nil, err
	}

	return attachmentInfoFromRecord(record), nil
}

// GetAttachmentData returns the metadata and raw bytes of an attachment
// owned by the user.
func (s *Store) GetAttachmentData(attachmentID, ownerID string) (*AttachmentInfo, []byte, error) {
	record, err := s.findOwnedAttachment(attachmentID, ownerID)
	if err != nil {
		return nil, nil, err
	}
	return s.readAttachmentData(record)
}

// GetPublicChatAttachment returns an attachment's metadata and bytes when it
// belongs to a chat that is currently public. It backs the read-only share
// page so unauthenticated visitors can load images from shared chats.
func (s *Store) GetPublicChatAttachment(chatID, attachmentID string) (*AttachmentInfo, []byte, error) {
	if _, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && visibility = {:visibility}",
		dbx.Params{"id": chatID, "visibility": VisibilityPublic},
	); err != nil {
		return nil, nil, ErrNotFound
	}
	record, err := s.App.FindFirstRecordByFilter(
		AttachmentsCollection,
		"id = {:id} && chat = {:chat}",
		dbx.Params{"id": attachmentID, "chat": chatID},
	)
	if err != nil {
		return nil, nil, ErrNotFound
	}
	return s.readAttachmentData(record)
}

// readAttachmentData loads an attachment record's metadata and raw bytes.
func (s *Store) readAttachmentData(record *core.Record) (*AttachmentInfo, []byte, error) {
	fsys, err := s.App.NewFilesystem()
	if err != nil {
		return nil, nil, err
	}
	defer fsys.Close()

	reader, err := fsys.GetReader(record.BaseFilesPath() + "/" + record.GetString("file"))
	if err != nil {
		return nil, nil, err
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, nil, err
	}

	return attachmentInfoFromRecord(record), data, nil
}

// GetAttachmentMarkdown returns up to maxBytes of the Markdown conversion
// stored with an attachment, owned by the user. Returns ErrNotFound when the
// attachment or its conversion does not exist.
func (s *Store) GetAttachmentMarkdown(attachmentID, ownerID string, maxBytes int) (string, error) {
	record, err := s.findOwnedAttachment(attachmentID, ownerID)
	if err != nil {
		return "", err
	}

	convertedName := record.GetString("converted_file")
	if convertedName == "" {
		return "", ErrNotFound
	}

	fsys, err := s.App.NewFilesystem()
	if err != nil {
		return "", err
	}
	defer fsys.Close()

	reader, err := fsys.GetReader(record.BaseFilesPath() + "/" + convertedName)
	if err != nil {
		return "", err
	}
	defer reader.Close()

	data, err := io.ReadAll(io.LimitReader(reader, int64(maxBytes)))
	if err != nil {
		return "", err
	}

	return string(data), nil
}

// DeleteChatAttachments removes all attachments linked to a chat.
// File blobs are removed by PocketBase on record deletion. Records are
// deleted in batches of 500 until none remain (a chat can hold more).
func (s *Store) DeleteChatAttachments(chatID, ownerID string) error {
	for {
		records, err := s.App.FindRecordsByFilter(
			AttachmentsCollection,
			"chat = {:chat} && owner = {:owner}",
			"",
			500, 0,
			dbx.Params{"chat": chatID, "owner": ownerID},
		)
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return nil
		}
		for _, r := range records {
			if err := s.App.Delete(r); err != nil {
				return err
			}
		}
	}
}

func (s *Store) findOwnedAttachment(attachmentID, ownerID string) (*core.Record, error) {
	record, err := s.App.FindFirstRecordByFilter(
		AttachmentsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": attachmentID, "owner": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	return record, nil
}

func attachmentInfoFromRecord(r *core.Record) *AttachmentInfo {
	return &AttachmentInfo{
		ID:        r.Id,
		Filename:  r.GetString("filename"),
		MediaType: r.GetString("media_type"),
		Size:      int64(r.GetInt("size")),
	}
}
