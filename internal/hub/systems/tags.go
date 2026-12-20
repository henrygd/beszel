package systems

import (
	"strings"
	"unicode/utf8"

	"ganigeorgiev.com/pocketbase/ozzo-validation/v4"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

const (
	// MaxTags is the most tags a system can have
	MaxTags = 20
	// MaxTagLength is the most characters a tag can have
	MaxTagLength = 32
)

// onRecordValidate normalizes a system's tags before the record is saved.
func onRecordValidate(e *core.RecordEvent) error {
	// GetStringSlice would turn a malformed value into an empty list and clear the tags
	var tags []string
	if err := e.Record.UnmarshalJSONField("tags", &tags); err != nil {
		return validation.Errors{"tags": validation.NewError("validation_tags_invalid", "Tags must be a list of strings.")}
	}
	tags, err := NormalizeTags(tags)
	if err != nil {
		return validation.Errors{"tags": err}
	}
	e.Record.Set("tags", tags)
	return e.Next()
}

// NormalizeTags trims each tag and drops empty ones and duplicates (ignoring case),
// keeping the first spelling. It returns an error if a tag is too long or contains
// a comma, or if there are too many tags.
func NormalizeTags(tags []string) ([]string, error) {
	normalized := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		tag = strings.Join(strings.Fields(tag), " ")
		if tag == "" {
			continue
		}
		if utf8.RuneCountInString(tag) > MaxTagLength {
			return nil, validation.NewError("validation_tag_too_long", "Tags can have at most 32 characters.")
		}
		// commas separate tags when typing or pasting them
		if strings.Contains(tag, ",") {
			return nil, validation.NewError("validation_tag_comma", "Tags can't contain commas.")
		}
		key := strings.ToLower(tag)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		normalized = append(normalized, tag)
	}
	if len(normalized) > MaxTags {
		return nil, validation.NewError("validation_too_many_tags", "Systems can have at most 20 tags.")
	}
	return normalized, nil
}
