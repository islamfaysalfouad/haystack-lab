package api

import (
	"context"
	"errors"
	"time"
)

var ErrNotFound = errors.New("not found")

// Meta is one row of the directory: everything we know about a photo and
// WHERE its bytes live. `Store` is the base URL of the photostore node that
// holds the file. Keeping it per photo (like Haystack's volume mapping) means
// we can add more photostore nodes later without changing old photos.
type Meta struct {
	ID          string    `json:"id" bson:"_id"`
	Name        string    `json:"name" bson:"name"`
	ContentType string    `json:"content_type" bson:"content_type"`
	Size        int64     `json:"size" bson:"size"`
	SHA256      string    `json:"sha256" bson:"sha256"`
	Store       string    `json:"store" bson:"store"`
	CreatedAt   time.Time `json:"created_at" bson:"created_at"`
}

// PublicMeta is what clients see: the internal Store address is hidden.
type PublicMeta struct {
	ID          string    `json:"id"`
	URL         string    `json:"url"`
	Name        string    `json:"name"`
	ContentType string    `json:"content_type"`
	Size        int64     `json:"size"`
	SHA256      string    `json:"sha256"`
	CreatedAt   time.Time `json:"created_at"`
}

func (m Meta) Public() PublicMeta {
	return PublicMeta{m.ID, "/photos/" + m.ID, m.Name, m.ContentType, m.Size, m.SHA256, m.CreatedAt}
}

// Directory is the metadata database (MongoDB in production).
// It is the source of truth: if it is down, the API cannot serve photos.
type Directory interface {
	Put(ctx context.Context, m Meta) error
	Get(ctx context.Context, id string) (Meta, error) // ErrNotFound if missing
	Delete(ctx context.Context, id string) error      // ErrNotFound if missing
	List(ctx context.Context, limit int) ([]Meta, error)
	Ping(ctx context.Context) error
	Close(ctx context.Context) error
}
