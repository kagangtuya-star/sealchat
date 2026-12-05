package service

import (
	"testing"

	"sealchat/model"
	"sealchat/protocol"
	"sealchat/utils"
)

func TestChannelIdentityVariantOptionalEmojiLifecycle(t *testing.T) {
	initTestDB(t)
	identity := &model.ChannelIdentityModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()},
		ChannelID:         utils.NewID(),
		UserID:            utils.NewID(),
		DisplayName:       "Actor",
	}
	if err := model.GetDB().Create(identity).Error; err != nil {
		t.Fatal(err)
	}
	input := &ChannelIdentityVariantInput{
		ChannelID: identity.ChannelID, IdentityID: identity.ID,
		Keyword: "calm", DisplayName: "Calm", Enabled: true,
	}
	created, err := ChannelIdentityVariantCreate(identity.UserID, input)
	if err != nil {
		t.Fatalf("create without emoji: %v", err)
	}
	assertSaved := func(id, keyword, emoji string) {
		t.Helper()
		saved, err := model.ChannelIdentityVariantGetByID(id)
		if err != nil || saved.SelectorEmoji != emoji {
			t.Fatalf("saved emoji: item=%#v, err=%v", saved, err)
		}
		matched, content, err := ChannelIdentityVariantMatchMessage(identity, "="+keyword+" hello")
		if err != nil || matched == nil || matched.ID != id || content != "hello" {
			t.Fatalf("automatic selection: item=%#v, content=%q, err=%v", matched, content, err)
		}
		selected, err := ChannelIdentityVariantValidateMessageVariant(identity.UserID, identity.ChannelID, identity, id)
		if err != nil || selected == nil || selected.ID != id {
			t.Fatalf("manual selection: item=%#v, err=%v", selected, err)
		}
		appearance := ResolveChannelIdentityAppearance(identity, saved)
		if appearance.VariantID != id || appearance.DisplayName != "Calm" {
			t.Fatalf("resolved appearance: %#v", appearance)
		}
	}
	assertSaved(created.ID, input.Keyword, "")
	input.SelectorEmoji = "🙂"
	if _, err := ChannelIdentityVariantUpdate(identity.UserID, created.ID, input); err != nil {
		t.Fatalf("set emoji: %v", err)
	}
	assertSaved(created.ID, input.Keyword, "🙂")
	input.SelectorEmoji = " \t "
	if _, err := ChannelIdentityVariantUpdate(identity.UserID, created.ID, input); err != nil {
		t.Fatalf("clear emoji: %v", err)
	}
	assertSaved(created.ID, input.Keyword, "")
	input.Keyword = "battle"
	second, err := ChannelIdentityVariantCreate(identity.UserID, input)
	if err != nil {
		t.Fatalf("create second variant without emoji: %v", err)
	}
	assertSaved(second.ID, "battle", "")
	assertSaved(created.ID, "calm", "")
	input.Keyword = ""
	if _, err := ChannelIdentityVariantUpdate(identity.UserID, created.ID, input); err == nil {
		t.Fatal("empty match content must still be rejected")
	}
}

func TestResolveChannelIdentityAppearanceKeepsIdentityAvatarDecoration(t *testing.T) {
	decoration := &protocol.AvatarDecoration{
		Enabled:              true,
		ResourceAttachmentID: "id:decoration-identity",
		Settings: protocol.AvatarDecorationSettings{
			Scale: 1.05,
		},
	}
	appearance := ResolveChannelIdentityAppearance(&model.ChannelIdentityModel{
		StringPKBaseModel:  model.StringPKBaseModel{ID: "identity-1"},
		DisplayName:        "频道角色",
		Color:              "#123456",
		AvatarAttachmentID: "avatar-1",
		AvatarDecorations:  protocol.AvatarDecorationList{*decoration},
	}, nil)

	if appearance == nil {
		t.Fatalf("expected resolved appearance")
	}
	if len(appearance.AvatarDecorations) != 1 {
		t.Fatalf("expected avatar decoration to be kept, got %d", len(appearance.AvatarDecorations))
	}
	if appearance.AvatarDecorations[0].ResourceAttachmentID != "id:decoration-identity" {
		t.Fatalf("expected avatar decoration resource attachment id to be preserved, got %q", appearance.AvatarDecorations[0].ResourceAttachmentID)
	}
}
