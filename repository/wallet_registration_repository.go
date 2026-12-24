package repository

import (
	"context"
	"fmt"
	"github.com/konrad2002/tmate-server/model"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"time"
)

type WalletRegistrationRepository struct {
	mongoDB    *mongo.Database
	collection *mongo.Collection
}

func NewWalletRegistrationRepository(mongoDB *mongo.Database) WalletRegistrationRepository {
	wr := WalletRegistrationRepository{
		mongoDB:    mongoDB,
		collection: mongoDB.Collection("wallet_registration"),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := wr.collection.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{
			Keys:    bson.D{{"device_library_id", 1}, {"pass_type_identifier", 1}, {"card_id", 1}},
			Options: options.Index().SetUnique(true),
		},
		{Keys: bson.D{{"card_id", 1}}},
	})
	if err != nil {
		fmt.Println("failed to create wallet_registration indexes:", err)
	}
	return wr
}

// Register stores or refreshes a device registration. created is false if it already existed.
func (wr *WalletRegistrationRepository) Register(reg model.WalletRegistration) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	now := time.Now()
	res, err := wr.collection.UpdateOne(ctx,
		bson.D{
			{"device_library_id", reg.DeviceLibraryId},
			{"pass_type_identifier", reg.PassTypeIdentifier},
			{"card_id", reg.CardId},
		},
		bson.D{
			{"$set", bson.D{{"push_token", reg.PushToken}, {"modified_at", now}}},
			{"$setOnInsert", bson.D{{"created_at", now}}},
		},
		options.Update().SetUpsert(true),
	)
	if err != nil {
		return false, err
	}
	return res.UpsertedCount > 0, nil
}

func (wr *WalletRegistrationRepository) Unregister(deviceLibraryId, passTypeIdentifier, cardId string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := wr.collection.DeleteOne(ctx, bson.D{
		{"device_library_id", deviceLibraryId},
		{"pass_type_identifier", passTypeIdentifier},
		{"card_id", cardId},
	})
	return err
}

func (wr *WalletRegistrationRepository) DeleteByPushToken(pushToken string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := wr.collection.DeleteMany(ctx, bson.D{{"push_token", pushToken}})
	return err
}

func (wr *WalletRegistrationRepository) find(filter bson.D) ([]model.WalletRegistration, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cursor, err := wr.collection.Find(ctx, filter)
	if err != nil {
		return nil, err
	}
	var regs []model.WalletRegistration
	if err := cursor.All(ctx, &regs); err != nil {
		return nil, err
	}
	return regs, nil
}

func (wr *WalletRegistrationRepository) GetByDevice(deviceLibraryId, passTypeIdentifier string) ([]model.WalletRegistration, error) {
	return wr.find(bson.D{{"device_library_id", deviceLibraryId}, {"pass_type_identifier", passTypeIdentifier}})
}

func (wr *WalletRegistrationRepository) GetByCardId(cardId string) ([]model.WalletRegistration, error) {
	return wr.find(bson.D{{"card_id", cardId}})
}
