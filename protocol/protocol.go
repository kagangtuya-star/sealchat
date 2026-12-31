package protocol

import (
	"bytes"
	"encoding/json"
)

type Channel struct {
	ID                      string      `json:"id"`
	WorldID                 string      `json:"worldId,omitempty"`
	Type                    ChannelType `json:"type"`
	Name                    string      `json:"name"`
	ParentID                string      `json:"parent_id" gorm:"null"`
	PermType                string      `json:"permType"`
	DefaultDiceExpr         string      `json:"defaultDiceExpr,omitempty"`
	BotCommandPrefixes      []string    `json:"botCommandPrefixes,omitempty"`
	BuiltInDiceEnabled      bool        `json:"builtInDiceEnabled"`
	BotFeatureEnabled       bool        `json:"botFeatureEnabled"`
	PrimaryBotID            string      `json:"primaryBotId,omitempty"`
	EventBotIDs             []string    `json:"eventBotIds,omitempty"`
	CharacterAPIEnabled     bool        `json:"characterApiEnabled"`
	CharacterAPIReason      string      `json:"characterApiReason,omitempty"`
	BotWhisperForwardConfig string      `json:"botWhisperForwardConfig"`
	BackgroundAttachmentId  string      `json:"backgroundAttachmentId"`
	BackgroundSettings      string      `json:"backgroundSettings"`
	// DiscussionParentID 非空时表示该频道是讨论区，机器人应按独立会话处理其状态。
	DiscussionParentID string `json:"discussionParentId,omitempty"`
}

type ChannelType int

const (
	TextChannelType ChannelType = iota
	VoiceChannelType
	CategoryChannelType
	DirectChannelType
)

type Guild struct {
	ID     string
	Name   string
	Avatar string
}

type GuildRole struct {
	ID          string
	Name        string
	Color       int
	Position    int
	Permissions int64
	Hoist       bool
	Mentionable bool
}

type User struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Nick          string `json:"nick"`
	Avatar        string `json:"avatar"`
	Discriminator string `json:"discriminator"`
	IsBot         bool   `json:"is_bot"`

	// UserID        string // Deprecated
	// Username      string // Deprecated
	// Nickname      string // Deprecated
}

type AvatarDecoration struct {
	ID                   string                   `json:"id,omitempty"`
	Enabled              bool                     `json:"enabled"`
	DecorationID         string                   `json:"decorationId,omitempty"`
	ResourceAttachmentID string                   `json:"resourceAttachmentId,omitempty"`
	FallbackAttachmentID string                   `json:"fallbackAttachmentId,omitempty"`
	Settings             AvatarDecorationSettings `json:"settings"`
}

type AvatarDecorationList []AvatarDecoration

func (l *AvatarDecorationList) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*l = nil
		return nil
	}
	if trimmed[0] == '[' {
		var list []AvatarDecoration
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		*l = AvatarDecorationList(list)
		return nil
	}
	var single AvatarDecoration
	if err := json.Unmarshal(trimmed, &single); err != nil {
		return err
	}
	*l = AvatarDecorationList{single}
	return nil
}

type AvatarDecorationSettings struct {
	Scale        float64 `json:"scale,omitempty"`
	OffsetX      int     `json:"offsetX,omitempty"`
	OffsetY      int     `json:"offsetY,omitempty"`
	Rotation     float64 `json:"rotation,omitempty"`
	ZIndex       int     `json:"zIndex,omitempty"`
	Opacity      float64 `json:"opacity,omitempty"`
	PlaybackRate float64 `json:"playbackRate,omitempty"`
	BlendMode    string  `json:"blendMode,omitempty"`
}

type ChannelIdentity struct {
	ID                       string               `json:"id"`
	SharedIdentityID         string               `json:"sharedIdentityId,omitempty"`
	SharedRevision           int64                `json:"sharedRevision,omitempty"`
	DisplayName              string               `json:"displayName"`
	Color                    string               `json:"color"`
	AvatarAttachmentID       string               `json:"avatarAttachmentId"`
	AvatarTextStyle          string               `json:"avatarTextStyle,omitempty"`
	AvatarDecoration         *AvatarDecoration    `json:"avatarDecoration,omitempty"`
	AvatarDecorations        AvatarDecorationList `json:"avatarDecorations,omitempty"`
	TheaterPresentation      *TheaterPresentation `json:"theaterPresentation,omitempty"`
	ChatSkin                 ChatSkin             `json:"chatSkin,omitempty"`
	IsDefault                bool                 `json:"isDefault"`
	IsTemporary              bool                 `json:"isTemporary"`
	VariantResetMatchMode    string               `json:"variantResetMatchMode,omitempty"`
	VariantResetMatchConfig  string               `json:"variantResetMatchConfig,omitempty"`
	VariantResetMatchContent string               `json:"variantResetMatchContent,omitempty"`
}

type CharacterCard struct {
	ID        string         `json:"id"`
	UserID    string         `json:"userId,omitempty"`
	ChannelID string         `json:"channelId,omitempty"`
	Name      string         `json:"name"`
	SheetType string         `json:"sheetType"`
	Attrs     map[string]any `json:"attrs"`
	UpdatedAt int64          `json:"updatedAt,omitempty"`
}

type GuildMember struct {
	ID       string           `json:"id"`
	User     *User            `json:"user"`
	Name     string           `json:"name"` // 指用户名吗？
	Nick     string           `json:"nick"`
	Avatar   string           `json:"avatar"`
	Title    string           `json:"title"`
	Roles    []string         `json:"roles"`
	JoinedAt int64            `json:"joined_at"`
	Identity *ChannelIdentity `json:"identity,omitempty"`
}

type Login struct {
	User     *User
	Platform string
	SelfID   string
	Status   Status
}

type Status int

const (
	StatusOffline Status = iota
	StatusOnline
	StatusConnect
	StatusDisconnect
	StatusReconnect
)

type Message struct {
	Version          int64              `json:"version,omitempty"`
	TTS              *MessageTTS        `json:"tts,omitempty"`
	ID               string             `json:"id"`
	MessageID        string             // Deprecated
	Channel          *Channel           `json:"channel"`
	Guild            *Guild             `json:"guild"`
	User             *User              `json:"user"`
	Identity         *MessageIdentity   `json:"identity,omitempty"`
	SenderRoleID     string             `json:"senderRoleId,omitempty"`
	Member           *GuildMember       `json:"member"`
	Content          string             `json:"content"`
	WidgetData       string             `json:"widgetData,omitempty"`
	Elements         []*Element         `json:"elements"`
	Timestamp        int64              `json:"timestamp"`
	Quote            *Message           `json:"quote"`
	CreatedAt        int64              `json:"createdAt"`
	UpdatedAt        int64              `json:"updatedAt"`
	DisplayOrder     float64            `json:"displayOrder"`
	IcMode           string             `json:"icMode"`
	IsWhisper        bool               `json:"isWhisper"`
	WhisperTo        *User              `json:"whisperTo"`
	WhisperToIds     []*User            `json:"whisperToIds,omitempty"`
	IsEdited         bool               `json:"isEdited"`
	EditCount        int                `json:"editCount"`
	EditedByUserId   string             `json:"editedByUserId,omitempty"`
	EditedByUserName string             `json:"editedByUserName,omitempty"`
	IsArchived       bool               `json:"isArchived"`
	ArchivedAt       int64              `json:"archivedAt"`
	ArchivedBy       string             `json:"archivedBy"`
	ArchiveReason    string             `json:"archiveReason"`
	IsPinned         bool               `json:"isPinned"`
	PinnedAt         int64              `json:"pinnedAt"`
	PinnedBy         string             `json:"pinnedBy"`
	IsDeleted        bool               `json:"isDeleted"`
	DeletedAt        int64              `json:"deletedAt"`
	DeletedBy        string             `json:"deletedBy"`
	ClientID         string             `json:"clientId,omitempty"`
	WhisperMeta      *WhisperMeta       `json:"whisperMeta,omitempty"`
	DiceVisual       *DiceVisualPayload `json:"diceVisual,omitempty"`
}

type MessageTTS struct {
	Status          string `json:"status"`
	AudioResourceID string `json:"audioResourceId,omitempty"`
	DurationMS      int64  `json:"durationMs,omitempty"`
	Format          string `json:"format,omitempty"`
	MessageRevision int    `json:"messageRevision"`
}

type MessageIdentity struct {
	AvatarTextStyle     string               `json:"avatarTextStyle,omitempty"`
	SharedIdentityID    string               `json:"sharedIdentityId,omitempty"`
	ID                  string               `json:"id"`
	VariantID           string               `json:"variantId,omitempty"`
	DisplayName         string               `json:"displayName"`
	Color               string               `json:"color"`
	AvatarAttachment    string               `json:"avatarAttachment"`
	AvatarDecoration    *AvatarDecoration    `json:"avatarDecoration,omitempty"`
	AvatarDecorations   AvatarDecorationList `json:"avatarDecorations,omitempty"`
	TheaterPresentation *TheaterPresentation `json:"theaterPresentation,omitempty"`
	ChatSkin            ChatSkin             `json:"chatSkin,omitempty"`
	IsTemporary         bool                 `json:"isTemporary"`
}

type ChannelPresence struct {
	User     *User `json:"user"`
	Latency  int64 `json:"latency"`
	Focused  bool  `json:"focused"`
	LastSeen int64 `json:"lastSeen"`
}

type AudioTrackState struct {
	Type             string   `json:"type"`
	AssetID          *string  `json:"assetId"`
	Volume           float64  `json:"volume"`
	Muted            bool     `json:"muted"`
	Solo             bool     `json:"solo"`
	FadeIn           int      `json:"fadeIn"`
	FadeOut          int      `json:"fadeOut"`
	IsPlaying        bool     `json:"isPlaying"`
	Position         float64  `json:"position"`
	LoopEnabled      bool     `json:"loopEnabled"`
	PlaybackRate     float64  `json:"playbackRate"`
	PlaylistFolderID *string  `json:"playlistFolderId,omitempty"`
	PlaylistMode     *string  `json:"playlistMode,omitempty"`
	PlaylistAssetIDs []string `json:"playlistAssetIds,omitempty"`
	PlaylistIndex    int      `json:"playlistIndex"`
}

type AudioPlaybackStatePayload struct {
	ChannelID            string            `json:"channelId"`
	SceneID              *string           `json:"sceneId"`
	Tracks               []AudioTrackState `json:"tracks"`
	IsPlaying            bool              `json:"isPlaying"`
	Position             float64           `json:"position"`
	BasePositionSec      float64           `json:"basePositionSec"`
	CapturedAtMs         int64             `json:"capturedAtMs"`
	LoopEnabled          bool              `json:"loopEnabled"`
	PlaybackRate         float64           `json:"playbackRate"`
	WorldPlaybackEnabled bool              `json:"worldPlaybackEnabled"`
	Revision             int64             `json:"revision"`
	UpdatedBy            string            `json:"updatedBy"`
	UpdatedAt            int64             `json:"updatedAt"`
	ScopeType            string            `json:"scopeType"`
	ScopeID              string            `json:"scopeId"`
}

type ChannelIForm struct {
	ID                string                    `json:"id"`
	ChannelID         string                    `json:"channelId"`
	SourceChannelID   string                    `json:"sourceChannelId,omitempty"`
	Name              string                    `json:"name"`
	Url               string                    `json:"url"`
	EmbedCode         string                    `json:"embedCode"`
	DefaultWidth      int                       `json:"defaultWidth"`
	DefaultHeight     int                       `json:"defaultHeight"`
	DefaultCollapsed  bool                      `json:"defaultCollapsed"`
	DefaultFloating   bool                      `json:"defaultFloating"`
	AllowPopout       bool                      `json:"allowPopout"`
	OrderIndex        int                       `json:"orderIndex"`
	MediaOptions      *ChannelIFormMediaOptions `json:"mediaOptions,omitempty"`
	CreatedBy         string                    `json:"createdBy,omitempty"`
	UpdatedBy         string                    `json:"updatedBy,omitempty"`
	CreatedAt         int64                     `json:"createdAt,omitempty"`
	UpdatedAt         int64                     `json:"updatedAt,omitempty"`
	WorldShared       bool                      `json:"worldShared,omitempty"`
	SharedRef         bool                      `json:"sharedRef,omitempty"`
	SharedWorldID     string                    `json:"sharedWorldId,omitempty"`
	Readonly          bool                      `json:"readonly,omitempty"`
	TemplateRef       string                    `json:"templateRef,omitempty"`
	TemplateOverrides any                       `json:"templateOverrides,omitempty"`
	TemplateOrigin    string                    `json:"templateOrigin,omitempty"`
	TemplateName      string                    `json:"templateName,omitempty"`
	TemplateMissing   bool                      `json:"templateMissing,omitempty"`
	TemplateArchived  bool                      `json:"templateArchived,omitempty"`
	BridgePolicy      *ChannelIFormBridgePolicy `json:"bridgePolicy,omitempty"`
	// Presentation is the shared web presentation (model.ChannelIFormPresentation);
	// it is omitted while nothing is configured.
	Presentation any `json:"presentation,omitempty"`
	// TemplatePresentation excludes channel overrides so editors can restore inherited values.
	TemplatePresentation any `json:"templatePresentation,omitempty"`
	// App marks a Channel App instance; old clients ignore it and see a form
	// without legacy bridge capabilities.
	App *ChannelIFormApp `json:"app,omitempty"`
}

type ChannelIFormApp struct {
	WorldAppID          string   `json:"worldAppId"`
	InstanceID          string   `json:"instanceId"`
	AppID               string   `json:"appId"`
	Name                string   `json:"name"`
	Version             string   `json:"version,omitempty"`
	Scope               string   `json:"scope"`
	WorldID             string   `json:"worldId"`
	OwnerChannelID      string   `json:"ownerChannelId,omitempty"`
	PublicHash          string   `json:"publicHash,omitempty"`
	EntryURL            string   `json:"entryUrl,omitempty"`
	Enabled             bool     `json:"enabled"`
	Available           bool     `json:"available"`
	Readiness           string   `json:"readiness,omitempty"`
	Capabilities        []string `json:"capabilities"`
	MissingCapabilities []string `json:"missingCapabilities,omitempty"`
	BackendStatus       string   `json:"backendStatus"`
	Generation          string   `json:"generation,omitempty"`
	Interop             bool     `json:"interop,omitempty"`
	// Presentation is the author recommendation from the app manifest.
	Presentation any `json:"presentation,omitempty"`
}

type ChannelIFormBridgePolicy struct {
	Enabled        bool     `json:"enabled"`
	AllowedOrigins []string `json:"allowedOrigins,omitempty"`
	Capabilities   []string `json:"capabilities,omitempty"`
}

type ChannelIFormEmbedEventPayload struct {
	ScopeType string `json:"scopeType,omitempty"`
	ScopeID   string `json:"scopeId,omitempty"`
	// WorldID/OwnerScope are set for world-owned app namespaces; ChannelID is
	// always the receiving channel.
	WorldID    string `json:"worldId,omitempty"`
	OwnerScope string `json:"ownerScope,omitempty"`
	EventID    string `json:"eventId"`
	ChannelID  string `json:"channelId"`
	FormID     string `json:"formId"`
	Seq        uint64 `json:"seq,omitempty"`
	Key        string `json:"key,omitempty"`
	Op         string `json:"op"`
	Revision   uint64 `json:"revision,omitempty"`
	Topic      string `json:"topic,omitempty"`
	Payload    any    `json:"payload,omitempty"`
	Value      any    `json:"value,omitempty"`
	At         int64  `json:"at"`
}

type ChannelIFormMediaOptions struct {
	AutoPlay   bool `json:"autoPlay"`
	AutoUnmute bool `json:"autoUnmute"`
	AutoExpand bool `json:"autoExpand"`
	AllowAudio bool `json:"allowAudio"`
	AllowVideo bool `json:"allowVideo"`
}

type ChannelIFormStatePayload struct {
	FormID     string  `json:"formId"`
	Floating   bool    `json:"floating"`
	Collapsed  bool    `json:"collapsed"`
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Minimized  bool    `json:"minimized"`
	Force      bool    `json:"force"`
	AutoPlay   bool    `json:"autoPlay"`
	AutoUnmute bool    `json:"autoUnmute"`
}

type ChannelIFormEventPayload struct {
	Forms         []*ChannelIForm            `json:"forms,omitempty"`
	Form          *ChannelIForm              `json:"form,omitempty"`
	States        []ChannelIFormStatePayload `json:"states,omitempty"`
	State         *ChannelIFormStatePayload  `json:"state,omitempty"`
	Action        string                     `json:"action,omitempty"`
	TargetUserIDs []string                   `json:"targetUserIds,omitempty"`
}

type ChannelImageLayoutItem struct {
	AttachmentID string `json:"attachmentId"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	UpdatedAt    int64  `json:"updatedAt,omitempty"`
}

type ChannelImageLayoutEventPayload struct {
	ChannelID  string                   `json:"channelId"`
	MessageID  string                   `json:"messageId"`
	Items      []ChannelImageLayoutItem `json:"items"`
	OperatorID string                   `json:"operatorId,omitempty"`
}

// ChannelWorkbenchEventPayload 只通知布局频道的修订号变化；客户端按自身权限重新拉取，
// 因此隐藏面板的定义不会随广播泄露给观看者。
type ChannelWorkbenchEventPayload struct {
	ActiveDesignID       string `json:"activeDesignId,omitempty"`
	SwitchRevision       uint64 `json:"switchRevision,omitempty"`
	ChannelID            string `json:"channelId"`
	LayoutRevision       uint64 `json:"layoutRevision"`
	PresentationRevision uint64 `json:"presentationRevision"`
	Reason               string `json:"reason,omitempty"`
	OperatorID           string `json:"operatorId,omitempty"`
}

type WhisperMeta struct {
	SenderMemberID     string   `json:"senderMemberId,omitempty"`
	SenderMemberName   string   `json:"senderMemberName,omitempty"`
	SenderUserID       string   `json:"senderUserId,omitempty"`
	SenderUserNick     string   `json:"senderUserNick,omitempty"`
	SenderUserName     string   `json:"senderUserName,omitempty"`
	TargetMemberID     string   `json:"targetMemberId,omitempty"`
	TargetMemberName   string   `json:"targetMemberName,omitempty"`
	TargetUserID       string   `json:"targetUserId,omitempty"`
	TargetUserNick     string   `json:"targetUserNick,omitempty"`
	TargetUserName     string   `json:"targetUserName,omitempty"`
	TargetUserIds      []string `json:"targetUserIds,omitempty"`
	TargetDisplayNames []string `json:"targetDisplayNames,omitempty"`
}

type MessageReorder struct {
	// Reset invalidates all cached orders after a channel-wide rebalance.
	Reset        bool    `json:"reset,omitempty"`
	MessageID    string  `json:"messageId"`
	ChannelID    string  `json:"channelId"`
	DisplayOrder float64 `json:"displayOrder"`
	BeforeID     string  `json:"beforeId,omitempty"`
	AfterID      string  `json:"afterId,omitempty"`
	ClientOpID   string  `json:"clientOpId,omitempty"`
}

type Button struct {
	ID string
}

type Command struct {
	Name        string
	Description map[string]string
	Arguments   []CommandDeclaration
	Options     []CommandDeclaration
	Children    []Command
}

type CommandDeclaration struct {
	Name        string
	Description map[string]string
	Type        string
	Required    bool
}

type Argv struct {
	Name      string
	Arguments []interface{}
	Options   map[string]interface{}
}

type EventName string

const EventWorldGlassBackgroundUpdated EventName = "world-glass-background-updated"
const EventWorldGlassForegroundUpdated EventName = "world-glass-foreground-updated"
const EventWorldParticleEffectsUpdated EventName = "world-particle-effects-updated"

type WorldGlassEventPayload struct {
	WorldID  string `json:"worldId"`
	Revision uint64 `json:"revision"`
}

type AvatarBotMutationPayload struct {
	RequestID            string  `json:"requestId"`
	ChannelID            string  `json:"channelId"`
	IdentityID           string  `json:"identityId"`
	ExpectedSourceCardID string  `json:"expectedSourceCardId"`
	StatID               string  `json:"statId"`
	Slot                 string  `json:"slot"`
	SourcePath           string  `json:"sourcePath"`
	Op                   string  `json:"op"`
	Value                float64 `json:"value"`
}

const (
	EventGenresAdded                    EventName = "genres-added"
	EventGenresDeleted                  EventName = "genres-deleted"
	EventMessage                        EventName = "message"
	EventMessageCreated                 EventName = "message-created"
	EventMessageDeleted                 EventName = "message-deleted"
	EventMessageUpdated                 EventName = "message-updated"
	EventMessageTTSUpdated              EventName = "message-tts-updated"
	EventTTSCapabilityUpdated           EventName = "tts-capability-updated"
	EventMessageArchived                EventName = "message-archived"
	EventMessageUnarchived              EventName = "message-unarchived"
	EventMessagePinned                  EventName = "message-pinned"
	EventMessageUnpinned                EventName = "message-unpinned"
	EventMessageReordered               EventName = "message-reordered"
	EventMessageRemoved                 EventName = "message-removed"
	EventMessageReaction                EventName = "message.reaction"
	EventInteractionCommand             EventName = "interaction/command"
	EventReactionAdded                  EventName = "reaction-added"
	EventReactionDeleted                EventName = "reaction-deleted"
	EventReactionDeletedOne             EventName = "reaction-deleted/one"
	EventReactionDeletedAll             EventName = "reaction-deleted/all"
	EventReactionDeletedEmoji           EventName = "reaction-deleted/emoji"
	EventSend                           EventName = "send"
	EventFriendRequest                  EventName = "friend-request"
	EventGuildRequest                   EventName = "guild-request"
	EventGuildMemberRequest             EventName = "guild-member-request"
	EventTypingPreview                  EventName = "typing-preview"
	EventChannelPresenceUpdated         EventName = "channel-presence-updated"
	EventChannelUpdated                 EventName = "channel-updated"
	EventAudioStateUpdated              EventName = "audio-state-updated"
	EventNetworkMusicUpdated            EventName = "network-music-updated"
	EventChannelIFormUpdated            EventName = "channel-iform-updated"
	EventChannelIFormPushed             EventName = "channel-iform-pushed"
	EventChannelIFormEmbed              EventName = "channel-iform-embed"
	EventChannelImageLayoutUpdated      EventName = "channel-image-layout-updated"
	EventChannelWorkbenchUpdated        EventName = "channel-workbench-updated"
	EventChannelWorkbenchSwitched       EventName = "channel-workbench-switched"
	EventChannelIdentitiesUpdated       EventName = "channel-identities-updated"
	EventWorldKeywordsUpdated           EventName = "world-keywords-updated"
	EventExternalGlossariesUpdated      EventName = "external-glossaries-updated"
	EventWorldExternalGlossariesUpdated EventName = "world-external-glossaries-updated"
	EventWorldUpdated                   EventName = "world-updated"
	EventWorldDice3DUpdated             EventName = "world-dice3d-updated"
	EventWorldMemberDice3DUpdated       EventName = "world-member-dice3d-updated"
	EventWorldCluePublished             EventName = "world-clue-published"
	EventWorldClueChanged               EventName = "world-clue-changed"
	EventWorldClueBoardChanged          EventName = "world-clue-board-changed"
	EventWorldScreenBoardChanged        EventName = "world-screen-board-changed"
	EventLobbyAnnouncementUpdated       EventName = "lobby-announcement-updated"
	// Sticky Note Events
	EventStickyNoteCreated EventName = "sticky-note-created"
	EventStickyNoteUpdated EventName = "sticky-note-updated"
	EventStickyNoteDeleted EventName = "sticky-note-deleted"
	EventStickyNotePushed  EventName = "sticky-note-pushed"
	// Character Card Events
	EventCharacterCardCreated EventName = "character-card-created"
	EventCharacterCardUpdated EventName = "character-card-updated"
	EventCharacterCardDeleted EventName = "character-card-deleted"
	// Character Card Badge Events
	EventCharacterCardBadgeUpdated  EventName = "character-card-badge-updated"
	EventCharacterCardBadgeSnapshot EventName = "character-card-badge-snapshot"
	// Online Character Card Events
	EventCharacterOnlineCardRequested EventName = "character-online-card-requested"
	EventCharacterOnlineCardUpdated   EventName = "character-online-card-updated"
	EventCharacterOnlineCardSnapshot  EventName = "character-online-card-snapshot"
	// Persistent Character Snapshot Events
	EventCharacterSnapshotUpdated           EventName = "character-snapshot-updated"
	EventCharacterSnapshotList              EventName = "character-snapshot-list"
	EventCharacterSnapshotProbe             EventName = "character-snapshot-probe"
	EventCharacterSnapshotSettingsUpdated   EventName = "character-snapshot-settings-updated"
	EventCharacterSnapshotPreferenceUpdated EventName = "character-snapshot-preference-updated"
	EventAvatarCardSettingsUpdated          EventName = "avatar-card-settings-updated"
	EventAvatarCardBotMutationRequest       EventName = "avatar-card-bot-mutation-request"
	EventWorldCharacterStateUpdated         EventName = "world-character-state-updated"
	// Character Remark Events
	EventCharacterRemarkUpdated  EventName = "character-remark-updated"
	EventCharacterRemarkSnapshot EventName = "character-remark-snapshot"
	// Quick Login Events
	EventQuickLoginRequested EventName = "quick-login-requested"
	// Theater Events
	EventTheaterSnapshot            EventName = "theater.snapshot"
	EventTheaterMutationApplied     EventName = "theater.mutation.applied"
	EventTheaterMutationRejected    EventName = "theater.mutation.rejected"
	EventTheaterResourceProcessing  EventName = "theater.resource.processing"
	EventTheaterResourceReady       EventName = "theater.resource.ready"
	EventTheaterResourceFailed      EventName = "theater.resource.failed"
	EventTheaterPreloadRequested    EventName = "theater.preload.requested"
	EventTheaterPointerTrace        EventName = "theater.pointer.trace"
	EventTheaterEffectTriggered     EventName = "theater.effect.triggered"
	EventTheaterSceneAudioTriggered EventName = "theater.scene.audio.triggered"
	EventTheaterVisibilityTriggered EventName = "theater.visibility.triggered"
	EventTheaterRendererCommand     EventName = "theater.renderer.command"
)

type TheaterEventPayload struct {
	WorldID   string `json:"worldId"`
	ChannelID string `json:"channelId"`
	RoomID    string `json:"roomId"`
	Revision  int64  `json:"revision"`
	EventID   string `json:"eventId"`
	Timestamp int64  `json:"timestamp"`
	Payload   any    `json:"payload"`
}

type QuickLoginRequestedPayload struct {
	RequestID        string `json:"requestId"`
	AccountInput     string `json:"accountInput"`
	RequestedAt      int64  `json:"requestedAt"`
	ExpiresAt        int64  `json:"expiresAt"`
	RequesterIP      string `json:"requesterIp"`
	RequesterBrowser string `json:"requesterBrowser"`
	RequesterDevice  string `json:"requesterDevice"`
}

// MessageContext 提供消息的上下文信息，用于 BOT 继承原消息属性
type MessageContext struct {
	ICMode          string `json:"icMode,omitempty"`          // 原消息的 IC/OOC 模式
	IsWhisper       bool   `json:"isWhisper,omitempty"`       // 原消息是否为悄悄话
	WhisperToUserID string `json:"whisperToUserId,omitempty"` // 悄悄话目标用户ID
	IsHiddenDice    bool   `json:"isHiddenDice,omitempty"`    // 是否为暗骰
	SenderUserID    string `json:"senderUserId,omitempty"`    // 原消息发送者ID
	InteractionID   string `json:"interactionId,omitempty"`   // 临时 BOT interaction 请求ID
	IsEphemeral     bool   `json:"isEphemeral,omitempty"`     // 是否为不持久化的临时消息
}

type MessageReactionEvent struct {
	MessageID string `json:"messageId"`
	Emoji     string `json:"emoji"`
	Count     int    `json:"count"`
	Action    string `json:"action"` // "add" | "remove"
	UserID    string `json:"userId"`
	Timestamp int64  `json:"timestamp"`
}

type Event struct {
	WorldPresentationController string                              `json:"worldPresentationController,omitempty"`
	WorldPresentationPlayback   *WorldPresentationPlayback          `json:"worldPresentationPlayback,omitempty"`
	WorldGlass                  *WorldGlassEventPayload             `json:"worldGlass,omitempty"`
	WorldParticleEffects        *WorldGlassEventPayload             `json:"worldParticleEffects,omitempty"`
	ID                          int64                               `json:"id"`
	Type                        EventName                           `json:"type"`
	SelfID                      string                              `json:"selfID"`
	Platform                    string                              `json:"platform"`
	Timestamp                   int64                               `json:"timestamp"`
	Argv                        *Argv                               `json:"argv"`
	Channel                     *Channel                            `json:"channel"`
	Guild                       *Guild                              `json:"guild"`
	Login                       *Login                              `json:"login"`
	Member                      *GuildMember                        `json:"member"`
	Message                     *Message                            `json:"message"`
	Operator                    *User                               `json:"operator"`
	Role                        *GuildRole                          `json:"role"`
	User                        *User                               `json:"user"`
	Button                      *Button                             `json:"button"`
	Typing                      *TypingPreview                      `json:"typing"`
	Reorder                     *MessageReorder                     `json:"reorder"`
	Presence                    []*ChannelPresence                  `json:"presence"`
	AudioState                  *AudioPlaybackStatePayload          `json:"audioState,omitempty"`
	IForm                       *ChannelIFormEventPayload           `json:"iform,omitempty"`
	ChannelImageLayout          *ChannelImageLayoutEventPayload     `json:"channelImageLayout,omitempty"`
	ChannelWorkbench            *ChannelWorkbenchEventPayload       `json:"channelWorkbench,omitempty"`
	StickyNote                  *StickyNoteEventPayload             `json:"stickyNote,omitempty"`
	WorldClue                   *WorldClueEventPayload              `json:"worldClue,omitempty"`
	WorldClueBoard              *WorldClueBoardEventPayload         `json:"worldClueBoard,omitempty"`
	WorldScreenBoard            *WorldScreenBoardEventPayload       `json:"worldScreenBoard,omitempty"`
	CharacterCard               *CharacterCardEventPayload          `json:"characterCard,omitempty"`
	CharacterCardBadge          *CharacterCardBadgeEventPayload     `json:"characterCardBadge,omitempty"`
	CharacterCardBadgeSnapshot  *CharacterCardBadgeSnapshotPayload  `json:"characterCardBadgeSnapshot,omitempty"`
	OnlineCharacterCardRequest  *OnlineCharacterCardRequestPayload  `json:"onlineCharacterCardRequest,omitempty"`
	OnlineCharacterCard         *OnlineCharacterCardEventPayload    `json:"onlineCharacterCard,omitempty"`
	OnlineCharacterCardSnapshot *OnlineCharacterCardSnapshotPayload `json:"onlineCharacterCardSnapshot,omitempty"`
	CharacterSnapshot           *CharacterSnapshotEventPayload      `json:"characterSnapshot,omitempty"`
	CharacterSnapshotList       *CharacterSnapshotListPayload       `json:"characterSnapshotList,omitempty"`
	CharacterSnapshotProbe      *CharacterSnapshotProbePayload      `json:"characterSnapshotProbe,omitempty"`
	CharacterSnapshotSettings   *CharacterSnapshotSettingsPayload   `json:"characterSnapshotSettings,omitempty"`
	CharacterSnapshotPreference *CharacterSnapshotPreferencePayload `json:"characterSnapshotPreference,omitempty"`
	AvatarCardSettings          *AvatarCardSettingsPayload          `json:"avatarCardSettings,omitempty"`
	AvatarCardBotMutation       *AvatarBotMutationPayload           `json:"avatarCardBotMutation,omitempty"`
	WorldCharacterState         *WorldCharacterStatePayload         `json:"worldCharacterState,omitempty"`
	CharacterRemark             *CharacterRemarkEventPayload        `json:"characterRemark,omitempty"`
	CharacterRemarkSnapshot     *CharacterRemarkSnapshotPayload     `json:"characterRemarkSnapshot,omitempty"`
	QuickLoginRequested         *QuickLoginRequestedPayload         `json:"quickLoginRequested,omitempty"`
	Theater                     *TheaterEventPayload                `json:"theater,omitempty"`
	ChannelIFormEmbed           *ChannelIFormEmbedEventPayload      `json:"channelIFormEmbed,omitempty"`
	MessageContext              *MessageContext                     `json:"messageContext,omitempty"`
	MessageReaction             *MessageReactionEvent               `json:"messageReaction,omitempty"`
	IsInteractiveUpdate         bool                                `json:"is_interactive_update,omitempty"`
}

type TypingState string

const (
	TypingStateIndicator TypingState = "indicator"
	TypingStateContent   TypingState = "content"
	TypingStateSilent    TypingState = "silent"
	// Deprecated aliases for backward compatibility with旧版本
	TypingStateOff TypingState = "off"
	TypingStateOn  TypingState = "on"
)

type TypingPreview struct {
	State        TypingState `json:"state"`
	Enabled      bool        `json:"enabled"`
	Content      string      `json:"content"`
	Mode         string      `json:"mode,omitempty"`
	MessageID    string      `json:"messageId,omitempty"`
	TargetUserID string      `json:"targetUserId,omitempty"`
	ICMode       string      `json:"icMode,omitempty"`
	Tone         string      `json:"tone,omitempty"`
	OrderKey     float64     `json:"orderKey,omitempty"`
	// DraftID 只关联同一份输入草稿的预览与停止事件，不入库、不替代消息 client_id。
	DraftID string `json:"draftId,omitempty"`
	// StartedAt 为服务端时间基准下的草稿输入起点（毫秒），仅在客户端声明草稿时长时提供。
	StartedAt int64 `json:"startedAt,omitempty"`
	// Placement 为草稿的明确落位，仅存连接内存、不入库。缺失表示旧客户端或接收者看不到锚点；
	// mode=auto 表示新客户端明确恢复自动。
	Placement *TypingPlacement `json:"placement,omitempty"`
}

// TypingPlacement 只以正式消息为锚点：mode 为 auto、before 或 after，后两者带 messageId。
type TypingPlacement struct {
	Mode      string `json:"mode"`
	MessageID string `json:"messageId,omitempty"`
}

type GatewayPayloadStructure struct {
	Op   Opcode      `json:"op"`
	Body interface{} `json:"body"`
}

// LatencyPayload 用于延迟探测的请求/响应体
// 客户端发送唯一 id 与客户端发送时间，服务端只需回显并可附带 serverSentAt 便于排查
type LatencyPayload struct {
	ID           string `json:"id"`
	ClientSentAt int64  `json:"clientSentAt"`
	ServerSentAt int64  `json:"serverSentAt,omitempty"`
}

type Opcode int

const (
	OpEvent Opcode = iota
	OpPing
	OpPong
	OpIdentify
	OpReady
	OpLatencyProbe
	OpLatencyResult
)

type GatewayBody struct {
	Event    Event
	Ping     struct{}
	Pong     struct{}
	Identify struct {
		Token    string
		Sequence int
	}
	Ready struct {
		Logins []Login
	}
}

type WebSocket struct {
	Connecting int
	Open       int
	Closing    int
	Closed     int
	ReadyState ReadyState
}

type ReadyState int

const (
	WebSocketConnecting ReadyState = iota
	WebSocketOpen
	WebSocketClosing
	WebSocketClosed
)

// StickyNote 便签数据结构
type StickyNote struct {
	ID          string                 `json:"id"`
	ChannelID   string                 `json:"channelId"`
	WorldID     string                 `json:"worldId"`
	FolderID    string                 `json:"folderId,omitempty"` // 所属文件夹
	Title       string                 `json:"title"`
	Content     string                 `json:"content"`
	ContentText string                 `json:"contentText"`
	Color       string                 `json:"color"`
	Appearance  *StickyNoteAppearance  `json:"appearance,omitempty"`
	CreatorID   string                 `json:"creatorId"`
	IsPublic    bool                   `json:"isPublic"`
	IsPinned    bool                   `json:"isPinned"`
	OrderIndex  int                    `json:"orderIndex"`
	NoteType    string                 `json:"noteType"`             // text/counter/list/slider/chat/timer/clock/roundCounter
	TypeData    string                 `json:"typeData,omitempty"`   // JSON 格式的类型特定数据
	Visibility  string                 `json:"visibility,omitempty"` // owner/editors/viewers/all
	ViewerIDs   string                 `json:"viewerIds,omitempty"`  // JSON 数组
	EditorIDs   string                 `json:"editorIds,omitempty"`  // JSON 数组
	DefaultX    int                    `json:"defaultX"`
	DefaultY    int                    `json:"defaultY"`
	DefaultW    int                    `json:"defaultW"`
	DefaultH    int                    `json:"defaultH"`
	CreatedAt   int64                  `json:"createdAt"`
	UpdatedAt   int64                  `json:"updatedAt"`
	Creator     *User                  `json:"creator,omitempty"`
	EditingLock *StickyNoteEditingLock `json:"editingLock,omitempty"`
}

// StickyNoteEditingLock 便签编辑锁
type StickyNoteEditingLock struct {
	UserID    string `json:"userId"`
	SessionID string `json:"sessionId,omitempty"`
	ExpireAt  int64  `json:"expireAt"`
	User      *User  `json:"user,omitempty"`
}

// StickyNoteUserState 用户便签状态
type StickyNoteUserState struct {
	NoteID    string `json:"noteId"`
	IsOpen    bool   `json:"isOpen"`
	PositionX int    `json:"positionX"`
	PositionY int    `json:"positionY"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Minimized bool   `json:"minimized"`
	ZIndex    int    `json:"zIndex"`
}

// StickyNoteLayout 便签推送布局比例（基于浏览器视口）
type StickyNoteLayout struct {
	XPct float64 `json:"xPct"`
	YPct float64 `json:"yPct"`
	WPct float64 `json:"wPct"`
	HPct float64 `json:"hPct"`
}

// StickyNoteFolder 便签文件夹
type StickyNoteFolder struct {
	ID         string              `json:"id"`
	ChannelID  string              `json:"channelId"`
	WorldID    string              `json:"worldId"`
	ParentID   string              `json:"parentId,omitempty"`
	Name       string              `json:"name"`
	Color      string              `json:"color,omitempty"`
	OrderIndex int                 `json:"orderIndex"`
	CreatorID  string              `json:"creatorId"`
	CreatedAt  int64               `json:"createdAt"`
	UpdatedAt  int64               `json:"updatedAt"`
	Children   []*StickyNoteFolder `json:"children,omitempty"`
}

// StickyNoteEventPayload 便签事件载荷
type StickyNoteEventPayload struct {
	Note          *StickyNote       `json:"note,omitempty"`
	Notes         []*StickyNote     `json:"notes,omitempty"`
	Action        string            `json:"action,omitempty"` // create/update/delete/push
	TargetUserIDs []string          `json:"targetUserIds,omitempty"`
	Layout        *StickyNoteLayout `json:"layout,omitempty"`
}

// CharacterCardEventPayload 角色卡事件载荷
type CharacterCardEventPayload struct {
	Card   *CharacterCard `json:"card,omitempty"`
	Action string         `json:"action,omitempty"` // create/update/delete
}

// CharacterCardBadgeEventPayload 角色徽章事件载荷
type CharacterCardBadgeEventPayload struct {
	IdentityID string         `json:"identityId,omitempty"`
	Template   string         `json:"template,omitempty"`
	Attrs      map[string]any `json:"attrs,omitempty"`
	Action     string         `json:"action,omitempty"` // update/clear
	UpdatedAt  int64          `json:"updatedAt,omitempty"`
}

// CharacterCardBadgeSnapshotPayload 角色徽章快照载荷
type CharacterCardBadgeSnapshotPayload struct {
	Items []*CharacterCardBadgeEventPayload `json:"items,omitempty"`
}

// OnlineCharacterCardData 在线成员当前人物卡只读数据
type OnlineCharacterCardData struct {
	Name         string         `json:"name,omitempty"`
	SheetType    string         `json:"sheetType,omitempty"`
	Attrs        map[string]any `json:"attrs,omitempty"`
	TemplateText string         `json:"templateText,omitempty"`
}

// OnlineCharacterCardItem 在线成员当前人物卡条目
type OnlineCharacterCardItem struct {
	UserID         string                   `json:"userId,omitempty"`
	Username       string                   `json:"username,omitempty"`
	UserNick       string                   `json:"userNick,omitempty"`
	UserColor      string                   `json:"userColor,omitempty"`
	IdentityID     string                   `json:"identityId,omitempty"`
	IdentityName   string                   `json:"identityName,omitempty"`
	IdentityColor  string                   `json:"identityColor,omitempty"`
	IdentityAvatar string                   `json:"identityAvatar,omitempty"`
	Card           *OnlineCharacterCardData `json:"card,omitempty"`
	UpdatedAt      int64                    `json:"updatedAt,omitempty"`
}

// OnlineCharacterCardRequestPayload 请求在线客户端上报当前人物卡
type OnlineCharacterCardRequestPayload struct {
	RequesterID string `json:"requesterId,omitempty"`
}

// OnlineCharacterCardEventPayload 在线成员人物卡事件载荷
type OnlineCharacterCardEventPayload struct {
	Item   *OnlineCharacterCardItem `json:"item,omitempty"`
	Action string                   `json:"action,omitempty"` // update/clear
}

// OnlineCharacterCardSnapshotPayload 在线成员人物卡快照载荷
type OnlineCharacterCardSnapshotPayload struct {
	Items []*OnlineCharacterCardItem `json:"items,omitempty"`
}

type CharacterSnapshotIdentity struct {
	ID                 string               `json:"id"`
	UserID             string               `json:"userId"`
	DisplayName        string               `json:"displayName,omitempty"`
	Color              string               `json:"color,omitempty"`
	AvatarAttachmentID string               `json:"avatarAttachmentId,omitempty"`
	AvatarDecorations  AvatarDecorationList `json:"avatarDecorations,omitempty"`
}

type CharacterSnapshotCard struct {
	Name                string         `json:"name,omitempty"`
	SheetType           string         `json:"sheetType,omitempty"`
	AvatarAttachmentID  string         `json:"avatarAttachmentId,omitempty"`
	Attrs               map[string]any `json:"attrs,omitempty"`
	TemplateText        string         `json:"templateText,omitempty"`
	PlatformTemplateRef string         `json:"platformTemplateRef,omitempty"`
}

type CharacterSnapshotData struct {
	Identity     CharacterSnapshotIdentity `json:"identity"`
	Card         *CharacterSnapshotCard    `json:"card,omitempty"`
	BadgeEnabled bool                      `json:"badgeEnabled,omitempty"`
	BadgeAttrs   map[string]any            `json:"badgeAttrs,omitempty"`
}

type CharacterSnapshotItem struct {
	ChannelID                  string                `json:"channelId"`
	IdentityID                 string                `json:"identityId"`
	UserID                     string                `json:"userId"`
	SourceType                 string                `json:"sourceType"`
	SourceCardID               string                `json:"sourceCardId,omitempty"`
	Data                       CharacterSnapshotData `json:"data"`
	BadgeTemplate              string                `json:"badgeTemplate,omitempty"`
	BadgeTemplateDisabled      bool                  `json:"badgeTemplateDisabled,omitempty"`
	TheaterOverlayTemplateJSON string                `json:"theaterOverlayTemplateJson,omitempty"`
	ContentHash                string                `json:"contentHash"`
	ServerRevision             int64                 `json:"serverRevision"`
	SourceUpdatedAt            int64                 `json:"sourceUpdatedAt,omitempty"`
	LastSeenAt                 int64                 `json:"lastSeenAt"`
}

type CharacterSnapshotEventPayload struct {
	Item   *CharacterSnapshotItem `json:"item,omitempty"`
	Action string                 `json:"action"` // update/clear
}

type CharacterSnapshotListPayload struct {
	ChannelID string                   `json:"channelId"`
	Items     []*CharacterSnapshotItem `json:"items"`
}

type CharacterSnapshotProbeItem struct {
	UserID         string `json:"userId"`
	IdentityID     string `json:"identityId"`
	ContentHash    string `json:"contentHash"`
	ServerRevision int64  `json:"serverRevision"`
}

type CharacterSnapshotProbePayload struct {
	ChannelID string                        `json:"channelId"`
	Items     []*CharacterSnapshotProbeItem `json:"items"`
	ProbedAt  int64                         `json:"probedAt"`
}

type CharacterSnapshotSettingsPayload struct {
	ChannelID                  string `json:"channelId"`
	BadgeTemplate              string `json:"badgeTemplate"`
	TheaterOverlayTemplateMode string `json:"theaterOverlayTemplateMode"`
	TheaterOverlayTemplateJSON string `json:"theaterOverlayTemplateJson"`
	SchemaVersion              int    `json:"schemaVersion"`
	ServerRevision             int64  `json:"serverRevision"`
	UpdatedBy                  string `json:"updatedBy,omitempty"`
}

type CharacterSnapshotPreferencePayload struct {
	ChannelID                  string `json:"channelId"`
	UserID                     string `json:"userId"`
	BadgeTemplateMode          string `json:"badgeTemplateMode"`
	BadgeTemplate              string `json:"badgeTemplate"`
	TheaterOverlayTemplateMode string `json:"theaterOverlayTemplateMode"`
	TheaterOverlayTemplateJSON string `json:"theaterOverlayTemplateJson"`
	SchemaVersion              int    `json:"schemaVersion"`
	ServerRevision             int64  `json:"serverRevision"`
}

type AvatarCardSettingsPayload struct {
	ChannelID         string `json:"channelId"`
	SourceMode        string `json:"sourceMode"`
	BotTemplateJSON   string `json:"botTemplateJson"`
	WorldTemplateJSON string `json:"worldTemplateJson"`
	SchemaVersion     int    `json:"schemaVersion"`
	ServerRevision    int64  `json:"serverRevision"`
	UpdatedBy         string `json:"updatedBy,omitempty"`
}

type WorldCharacterStatePayload struct {
	WorldID          string         `json:"worldId"`
	IdentityID       string         `json:"identityId"`
	UserID           string         `json:"userId"`
	SharedIdentityID string         `json:"sharedIdentityId,omitempty"`
	SubjectKey       string         `json:"subjectKey"`
	Attrs            map[string]any `json:"attrs"`
	Revision         int64          `json:"revision"`
}

type WorldCharacterStateListPayload struct {
	ChannelID string                        `json:"channelId"`
	WorldID   string                        `json:"worldId"`
	Items     []*WorldCharacterStatePayload `json:"items"`
}

// CharacterRemarkEventPayload 角色备注事件载荷
type CharacterRemarkEventPayload struct {
	IdentityID string `json:"identityId,omitempty"`
	UserID     string `json:"userId,omitempty"`
	Content    string `json:"content,omitempty"`
	Revision   int64  `json:"revision,omitempty"`
	Action     string `json:"action,omitempty"` // update/clear
}

// CharacterRemarkSnapshotPayload 角色备注快照载荷
type CharacterRemarkSnapshotPayload struct {
	Items []*CharacterRemarkEventPayload `json:"items,omitempty"`
}
