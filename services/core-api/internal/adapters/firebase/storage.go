package firebaseadapter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"cloud.google.com/go/storage"
	firebase "firebase.google.com/go/v4"
	"google.golang.org/api/option"

	"discareer.co.uk/core-api/internal/domain"
)

type StorageClient struct {
	bucket *storage.BucketHandle
}

func NewStorageClient(ctx context.Context, adminKeyJSON, bucketName string) (*StorageClient, error) {
	bucketName = strings.TrimSpace(bucketName)
	if bucketName == "" {
		return nil, fmt.Errorf("FIREBASE_STORAGE_BUCKET is required")
	}
	app, err := firebase.NewApp(ctx, &firebase.Config{StorageBucket: bucketName}, option.WithAuthCredentialsJSON(option.ServiceAccount, []byte(adminKeyJSON)))
	if err != nil {
		return nil, fmt.Errorf("init firebase storage app: %w", err)
	}
	client, err := app.Storage(ctx)
	if err != nil {
		return nil, fmt.Errorf("init firebase storage client: %w", err)
	}
	bkt, err := client.DefaultBucket()
	if err != nil {
		return nil, fmt.Errorf("open firebase default bucket: %w", err)
	}
	return &StorageClient{bucket: bkt}, nil
}

// Download fetches an object with a hard maxBytes cap via io.LimitReader.
func (s *StorageClient) Download(ctx context.Context, objectPath string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = domain.MaxCVFileBytes
	}
	reader, err := s.bucket.Object(objectPath).NewReader(ctx)
	if err != nil {
		if errors.Is(err, storage.ErrObjectNotExist) {
			return nil, domain.ErrFileNotFound
		}
		return nil, fmt.Errorf("open storage object: %w", err)
	}
	defer func() { _ = reader.Close() }()

	data, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read storage object: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, domain.ErrFileTooLarge
	}
	return data, nil
}
