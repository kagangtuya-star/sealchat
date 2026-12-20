package service

import (
	"encoding/json"
	"errors"
	"strings"

	"sealchat/model"
)

// Only consume the scene captured by the committed switch, never client tracks.
func applyMemberSceneMusic(actorID string, command TheaterMutationCommand, scene TheaterSceneSnapshot, revision int64) (*AudioPlaybackStateSnapshot, error) {
	var state struct {
		MusicSnapshot json.RawMessage `json:"musicSnapshot"`
	}
	if err := json.Unmarshal(scene.State, &state); err != nil {
		return nil, err
	}
	if len(state.MusicSnapshot) == 0 || string(state.MusicSnapshot) == "null" {
		return nil, nil
	}
	var raw any
	if err := json.Unmarshal(state.MusicSnapshot, &raw); err != nil {
		return nil, err
	}
	if err := validateTheaterMusicSnapshot(raw); err != nil {
		return nil, err
	}
	type assetRef struct {
		AssetID string `json:"assetId"`
	}
	var music struct {
		Tracks []struct {
			AudioTrackState
			Asset    *assetRef  `json:"asset"`
			Playlist []assetRef `json:"playlist"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal(state.MusicSnapshot, &music); err != nil {
		return nil, err
	}
	channelID := strings.TrimSpace(command.InputChannelID)
	input := AudioPlaybackUpdateInput{
		ChannelID: channelID, ActorID: actorID, Persist: true, PlaybackRate: 1,
		WorldPlaybackEnabled: true, SyncReason: "theater-scene-music",
	}
	for _, saved := range music.Tracks {
		track := saved.AudioTrackState
		for _, item := range saved.Playlist {
			if item.AssetID != "" {
				track.PlaylistAssetIDs = append(track.PlaylistAssetIDs, item.AssetID)
			}
		}
		if saved.Asset != nil {
			track.AssetID = &saved.Asset.AssetID
		} else if len(track.PlaylistAssetIDs) > track.PlaylistIndex {
			track.AssetID = &track.PlaylistAssetIDs[track.PlaylistIndex]
		}
		track.IsPlaying = track.AssetID != nil
		input.IsPlaying = input.IsPlaying || track.IsPlaying
		input.Tracks = append(input.Tracks, track)
	}
	if !input.IsPlaying {
		return nil, nil
	}
	_, channel, err := resolveTheaterScope(command.WorldID, channelID)
	if err != nil || channel == nil || channel.Status != model.ChannelStatusActive {
		return nil, errors.New("invalid scene music channel")
	}
	member, err := model.MemberGetByUserIDAndChannelIDBase(actorID, channelID, "", false)
	if err != nil || member == nil {
		return nil, errors.New("scene music requires channel membership")
	}
	current, err := AudioGetPlaybackState(channelID)
	if err != nil {
		return nil, err
	}
	if current != nil {
		input.WorldPlaybackEnabled = current.WorldPlaybackEnabled
		input.ExpectedScopeType, input.ExpectedScopeID, input.BaseRevision = current.ScopeType, current.ScopeID, current.Revision
		input.LoopEnabled, input.PlaybackRate = current.LoopEnabled, current.PlaybackRate
		for _, track := range current.Tracks {
			if track.Type != "music" && track.Type != "ambience" && track.Type != "sfx" {
				input.Tracks = append(input.Tracks, track)
			}
		}
	}
	room, err := model.TheaterRoomFindByScope(command.WorldID, "")
	if err != nil || room == nil || room.Revision < revision || room.ActiveSceneID != scene.ID || room.ConstructionSceneID != "" {
		return nil, err
	}
	return AudioUpsertPlaybackState(input)
}
