// Package core defines the shared content contract for all transports.
package core

import "errors"

var (
	ErrInvalid     = errors.New("core: invalid request")
	ErrNotFound    = errors.New("core: not found")
	ErrConflict    = errors.New("core: revision or unique key conflict")
	ErrForbidden   = errors.New("core: forbidden")
	ErrUnavailable = errors.New("core: service unavailable")
)

// I18n defines the locales shared by all collections in a schema.
type I18n struct {
	Default  string   `yaml:"default" json:"default"`
	Locales  []string `yaml:"locales" json:"locales"`
	Fallback bool     `yaml:"fallback" json:"fallback"`
}

type Field struct {
	Localized   bool             `yaml:"localized" json:"localized,omitempty"`
	Fields      map[string]Field `yaml:"fields" json:"fields,omitempty"`
	PublicWhen  string           `yaml:"publicWhen" json:"publicWhen,omitempty"`
	Type        string           `yaml:"type" json:"type"`
	Required    bool             `yaml:"required" json:"required,omitempty"`
	Unique      bool             `yaml:"unique" json:"unique,omitempty"`
	Private     bool             `yaml:"private" json:"private,omitempty"`
	Max         int              `yaml:"max" json:"max,omitempty"`
	Description string           `yaml:"description" json:"description,omitempty"`
}
type Collection struct {
	I18n        *I18n            `yaml:"-" json:"i18n,omitempty"`
	Singleton   bool             `yaml:"singleton" json:"singleton,omitempty"`
	Name        string           `yaml:"name" json:"name"`
	Description string           `yaml:"description" json:"description"`
	Fields      map[string]Field `yaml:"fields" json:"fields"`
	Search      []string         `yaml:"search" json:"search"`
	Filters     []string         `yaml:"filters" json:"filters"`
	Sort        []string         `yaml:"sort" json:"sort"`
	DefaultSort string           `yaml:"defaultSort" json:"defaultSort"`
}
type Schema map[string]Collection
type Data = map[string]any
type Record struct {
	Locale           string   `json:"locale,omitempty"`
	AvailableLocales []string `json:"available_locales,omitempty"`
	SourceRevision   int64    `json:"source_revision,omitempty"`
	ID               int64    `json:"id"`
	Revision         int64    `json:"revision"`
	Published        bool     `json:"published"`
	Data             Data     `json:"data"`
	Actor            string   `json:"actor,omitempty"`
	Action           string   `json:"action,omitempty"`
}
type Query struct {
	Locale string            `json:"locale,omitempty"`
	Q      string            `json:"q,omitempty"`
	Filter map[string]string `json:"filter,omitempty"`
	Sort   string            `json:"sort,omitempty"`
	Limit  int               `json:"limit,omitempty"`
	Offset int               `json:"offset,omitempty"`
}
type Page struct {
	Items []Record `json:"items"`
	Total int      `json:"total"`
}
