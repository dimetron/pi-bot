package desktop

import (
	"errors"
	"fmt"

	"github.com/dimetron/pi-bot/internal/settings"
)

// Theme is the saved appearance (spec 117): system, light or dark.
func (s *Service) Theme() string {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	saved, _ := settings.Load(path)
	return settings.ThemeOf(saved.Theme)
}

// SetTheme saves the appearance and tells every window, which apply it at once.
func (s *Service) SetTheme(theme string) error {
	if theme != settings.ThemeSystem && theme != settings.ThemeLight && theme != settings.ThemeDark {
		return fmt.Errorf("unknown theme %q", theme)
	}
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	if path == "" {
		return errors.New("settings are not available")
	}
	s.saveMu.Lock()
	saved, err := settings.Load(path)
	if err == nil {
		saved.Theme = theme
		if theme == settings.ThemeSystem {
			saved.Theme = ""
		}
		err = settings.Save(path, saved)
	}
	s.saveMu.Unlock()
	if err != nil {
		return err
	}
	s.emit("theme", theme)
	return nil
}
