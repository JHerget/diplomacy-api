package game

import (
	"context"
	"diplomacy-api/internal/models"
	"errors"
	"maps"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var ErrConflict = errors.New("game resource changed")

type Repository struct {
	collection *mongo.Collection
}

type GameFilter struct {
	ExternalID *string
	InProgress *bool
}

func NewRepository(db *mongo.Client) *Repository {
	return &Repository{
		collection: db.Database("diplomacy").Collection("games"),
	}
}

func gameFilter(gameID string) (bson.M, error) {
	id, err := primitive.ObjectIDFromHex(gameID)
	if err != nil {
		return nil, err
	}
	return bson.M{"_id": id, "isDeleted": bson.M{"$ne": true}}, nil
}

func (r *Repository) Get(ctx context.Context, id string) (*models.Game, error) {
	var game models.Game

	filter, err := gameFilter(id)
	if err != nil {
		return nil, err
	}

	err = r.collection.FindOne(ctx, filter).Decode(&game)
	if err != nil {
		return nil, err
	}

	return &game, nil
}

func (r *Repository) GetAll(ctx context.Context, filter GameFilter) ([]*models.Game, error) {
	var games []*models.Game

	query := bson.M{
		"isDeleted": bson.M{"$ne": true},
	}
	if filter.ExternalID != nil {
		query["externalId"] = *filter.ExternalID
	}
	if filter.InProgress != nil {
		query["inProgress"] = *filter.InProgress
	}

	cursor, err := r.collection.Find(ctx, query)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	if err := cursor.All(ctx, &games); err != nil {
		return nil, err
	}

	return games, nil
}

func (r *Repository) Create(ctx context.Context, game *models.Game) error {
	result, err := r.collection.InsertOne(ctx, game)
	if err != nil {
		return err
	}

	if oid, ok := result.InsertedID.(primitive.ObjectID); ok {
		game.ID = oid.Hex()
	}

	return nil
}

func (r *Repository) Update(ctx context.Context, game *models.Game) error {
	objectID, err := primitive.ObjectIDFromHex(game.ID)
	if err != nil {
		return err
	}

	result, err := r.collection.UpdateOne(
		ctx,
		bson.M{"_id": objectID},
		bson.M{
			"$set": bson.M{
				"ownerId":           game.OwnerID,
				"map":               game.Map,
				"board":             game.Board,
				"players":           game.Players,
				"turns":             game.Turns,
				"daysPerTurn":       game.DaysPerTurn,
				"turnStartHour":     game.TurnStartHour,
				"timezone":          game.Timezone,
				"startDate":         game.StartDate,
				"endDate":           game.EndDate,
				"inProgress":        game.InProgress,
				"isDeleted":         game.IsDeleted,
				"randomAssignments": game.RandomAssignments,
				"playerCount":       game.PlayerCount,
			},
		},
	)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}

	return nil
}

func (r *Repository) Delete(ctx context.Context, id string) error {
	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return err
	}

	result, err := r.collection.UpdateOne(
		ctx,
		bson.M{"_id": objectID},
		bson.M{"$set": bson.M{"isDeleted": true}},
	)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}

	return nil
}

func (r *Repository) updatePart(ctx context.Context, gameID string, match, update bson.M, opts ...*options.UpdateOptions) error {
	filter, err := gameFilter(gameID)
	if err != nil {
		return err
	}
	maps.Copy(filter, match)
	result, err := r.collection.UpdateOne(ctx, filter, update, opts...)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return ErrConflict
	}
	return nil
}

func (r *Repository) AssignPlayers(ctx context.Context, gameID, userID string, selected []*models.Player) error {
	if len(selected) == 0 {
		return ErrConflict
	}
	slots := make(bson.A, 0, len(selected))
	available := make(bson.A, 0, len(selected))
	for _, player := range selected {
		slot := bson.M{"id": player.ID, "name": player.Name, "color": player.Color, "userID": nil}
		available = append(available, bson.M{"players": bson.M{"$elemMatch": slot}})
		slots = append(slots, bson.M{"slot.id": player.ID, "slot.name": player.Name, "slot.userID": nil})
	}
	match := bson.M{"players.userID": bson.M{"$ne": userID}, "$and": available}
	update := bson.M{"$set": bson.M{"players.$[slot].userID": userID, "players.$[slot].isPlaying": true}}
	opts := options.Update().SetArrayFilters(options.ArrayFilters{
		Filters: []any{bson.M{"$or": slots}},
	})
	return r.updatePart(ctx, gameID, match, update, opts)
}

func (r *Repository) UpdatePlayer(ctx context.Context, gameID string, before, after models.Player) error {
	return r.updatePart(ctx, gameID, bson.M{"players": bson.M{"$elemMatch": before}},
		bson.M{"$set": bson.M{"players.$": after}})
}

func (r *Repository) DeactivatePlayer(ctx context.Context, gameID string, before models.Player) error {
	return r.updatePart(ctx, gameID, bson.M{"players": bson.M{"$elemMatch": before}},
		bson.M{"$set": bson.M{"players.$.isPlaying": false}})
}

func (r *Repository) UpdateTurn(ctx context.Context, gameID string, before, after models.Turn) error {
	return r.updatePart(ctx, gameID, bson.M{"turns": bson.M{"$elemMatch": before}},
		bson.M{"$set": bson.M{"turns.$": after}})
}

func (r *Repository) DeleteTurn(ctx context.Context, gameID string, before models.Turn) error {
	return r.updatePart(ctx, gameID, bson.M{"turns": bson.M{"$elemMatch": before}},
		bson.M{"$pull": bson.M{"turns": bson.M{"id": before.ID}}})
}

func (r *Repository) SavePlayerOrders(ctx context.Context, gameID string, turn *models.Turn, sheet models.Order) (*models.Game, error) {
	filter, err := gameFilter(gameID)
	if err != nil {
		return nil, err
	}
	inactive := bson.M{"name": sheet.PlayerName, "isPlaying": bson.M{"$ne": true}}
	filter["players"] = bson.M{"$not": bson.M{"$elemMatch": inactive}}

	write := func(turnMatch, update bson.M, sheetFilters ...any) (*models.Game, error) {
		turnMatch["id"] = turn.ID
		filter["turns"] = bson.M{"$elemMatch": turnMatch}
		filters := append([]any{bson.M{"turn.id": turn.ID}}, sheetFilters...)
		opts := options.FindOneAndUpdate().SetReturnDocument(options.After).
			SetArrayFilters(options.ArrayFilters{Filters: filters})
		var saved models.Game
		err := r.collection.FindOneAndUpdate(ctx, filter, update, opts).Decode(&saved)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrConflict
		}
		if err != nil {
			return nil, err
		}
		return &saved, nil
	}

	if turn.Orders == nil {
		// Older turns can store orders as null; $push needs an array.
		saved, err := write(bson.M{"orders": nil},
			bson.M{"$set": bson.M{"turns.$[turn].orders": []models.Order{sheet}}})
		if err != ErrConflict {
			return saved, err
		}
	}
	if _, exists := turn.FindPlayerOrder(sheet.PlayerName); !exists {
		absent := bson.M{"orders": bson.M{"$type": "array"}, "orders.playerName": bson.M{"$ne": sheet.PlayerName}}
		saved, err := write(absent, bson.M{"$push": bson.M{"turns.$[turn].orders": sheet}})
		if err != ErrConflict {
			return saved, err
		}
		// A concurrent first submission for this power may have created the sheet.
	}
	return write(bson.M{"orders.playerName": sheet.PlayerName},
		bson.M{"$set": bson.M{"turns.$[turn].orders.$[sheet].value": sheet.Value}},
		bson.M{"sheet.playerName": sheet.PlayerName})
}
