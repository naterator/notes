package notebook

import (
	"errors"
	"fmt"
	"strings"

	"github.com/naterator/notes/internal/category"
)

// ErrInvalidInput marks malformed note arguments that a caller can correct.
var ErrInvalidInput = errors.New("invalid note input")

// ValidateNewOptions checks creation arguments without creating a file or reading a template.
func (s *Store) ValidateNewOptions(o NewOptions) error {
	if strings.TrimSpace(o.Title) == "" {
		return fmt.Errorf("title is required: %w", ErrInvalidInput)
	}
	if hasControl(o.Title) {
		return fmt.Errorf("title contains control characters: %w", ErrInvalidInput)
	}
	if o.Category != "" {
		if _, err := category.Normalize(o.Category); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
	}
	if err := ValidateTags(o.Tags); err != nil {
		return err
	}
	if o.Path != "" {
		if hasControl(o.Path) {
			return fmt.Errorf("new note path contains control characters: %w", ErrInvalidInput)
		}
		_, _, err := s.Resolve(o.Path)
		return err
	}
	return nil
}

// ValidateTags checks tag arguments using the same rules as note creation and edits.
func ValidateTags(tags []string) error {
	if _, err := cleanTags(tags); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return nil
}
