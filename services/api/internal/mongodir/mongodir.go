// Package mongodir implements api.Directory on top of MongoDB.
package mongodir

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/islamfaysalfouad/haystack-lab/services/api/internal/api"
)

type Dir struct {
	client *mongo.Client
	coll   *mongo.Collection
}

var _ api.Directory = (*Dir)(nil)

func New(ctx context.Context, uri, dbName string) (*Dir, error) {
	client, err := mongo.Connect(options.Client().
		ApplyURI(uri).
		SetServerSelectionTimeout(3 * time.Second))
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, nil); err != nil {
		client.Disconnect(ctx)
		return nil, err
	}
	coll := client.Database(dbName).Collection("photos")
	// _id (the photo id) is indexed automatically; this index serves "latest photos".
	_, err = coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "created_at", Value: -1}},
	})
	if err != nil {
		client.Disconnect(ctx)
		return nil, err
	}
	return &Dir{client: client, coll: coll}, nil
}

func (d *Dir) Put(ctx context.Context, m api.Meta) error {
	_, err := d.coll.InsertOne(ctx, m)
	return err
}

func (d *Dir) Get(ctx context.Context, id string) (api.Meta, error) {
	var m api.Meta
	err := d.coll.FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return api.Meta{}, api.ErrNotFound
	}
	return m, err
}

func (d *Dir) Delete(ctx context.Context, id string) error {
	res, err := d.coll.DeleteOne(ctx, bson.D{{Key: "_id", Value: id}})
	if err != nil {
		return err
	}
	if res.DeletedCount == 0 {
		return api.ErrNotFound
	}
	return nil
}

func (d *Dir) List(ctx context.Context, limit int) ([]api.Meta, error) {
	cur, err := d.coll.Find(ctx, bson.D{},
		options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, err
	}
	var out []api.Meta
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *Dir) Ping(ctx context.Context) error { return d.client.Ping(ctx, nil) }

func (d *Dir) Close(ctx context.Context) error { return d.client.Disconnect(ctx) }
