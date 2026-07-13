package runner

import (
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

type Lock struct {
	TaskID    string    `yaml:"task_id"`
	Role      string    `yaml:"role"`
	SessionID string    `yaml:"session_id"`
	Runner    string    `yaml:"runner"`
	PID       int       `yaml:"pid"`
	StartedAt time.Time `yaml:"started_at"`
}

func WriteLock(path string, lock Lock) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	data, err := yaml.Marshal(lock)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func ReadLock(path string) (Lock, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Lock{}, err
	}

	var lock Lock
	if err := yaml.Unmarshal(data, &lock); err != nil {
		return Lock{}, err
	}
	return lock, nil
}

func RemoveLock(path string) error {
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
