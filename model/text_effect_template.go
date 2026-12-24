package model

// TextEffectTemplateModel stores reusable CSS/JS text effects. Rich text marks and
// presentation effects only keep a template ID; code is delivered by the runtime
// resolver after scope, access and policy checks.
type TextEffectTemplateModel struct {
	StringPKBaseModel
	ScopeType string `gorm:"size:16;not null;index:idx_text_effect_template_scope,priority:1"`
	ScopeID   string `gorm:"size:100;not null;index:idx_text_effect_template_scope,priority:2"`
	Kind      string `gorm:"size:16;not null"`
	Name      string `gorm:"size:100;not null"`
	// Size lets GORM choose mediumtext on MySQL (TEXT only holds 64 KiB).
	CSS       string `gorm:"size:262144"`
	JS        string `gorm:"size:262144" json:"-"`
	Enabled   bool   `gorm:"not null"`
	SortOrder int    `gorm:"not null;index:idx_text_effect_template_scope,priority:3"`
	CreatedBy string `gorm:"size:100;not null"`
	UpdatedBy string `gorm:"size:100;not null"`
}

func (TextEffectTemplateModel) TableName() string { return "text_effect_templates" }
