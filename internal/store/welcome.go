package store

import (
 "context"
 "github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
 "go.mongodb.org/mongo-driver/bson"
 "go.mongodb.org/mongo-driver/mongo/options"
)
type GroupWelcome struct {
 ChatID int64 `bson:"_id"`
 Text string `bson:"text"`
 PhotoFileID string `bson:"photo_file_id,omitempty"`
 VideoFileID string `bson:"video_file_id,omitempty"`
 Buttons telegram.InlineKeyboard `bson:"buttons,omitempty"`
}
func (s *Store) SaveGroupWelcome(ctx context.Context,w GroupWelcome) error {
 _,err:=s.welcomes.ReplaceOne(ctx,bson.M{"_id":w.ChatID},w,options.Replace().SetUpsert(true)); return err
}
func (s *Store) GetGroupWelcome(ctx context.Context,id int64)(*GroupWelcome,error) {
 var w GroupWelcome; err:=s.welcomes.FindOne(ctx,bson.M{"_id":id}).Decode(&w); if err!=nil{return nil,err}; return &w,nil
}
func (s *Store) RemoveGroupWelcome(ctx context.Context,id int64) error {
 _,err:=s.welcomes.DeleteOne(ctx,bson.M{"_id":id}); return err
}
