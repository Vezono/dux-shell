package googlecalendar

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/AvengeMedia/DankMaterialShell/core/internal/log"
	"github.com/AvengeMedia/DankMaterialShell/core/internal/utils"
)

// accountsFilePath is the on-disk record of which accounts are connected.
// Only non-secret metadata (id, provider, email) lives here — refresh
// tokens live exclusively in the Secret Service (see secret_store.go).
func accountsFilePath() string {
	return filepath.Join(utils.XDGStateHome(), "DankMaterialShell", "googlecalendar-accounts.json")
}

func loadAccounts() []Account {
	data, err := os.ReadFile(accountsFilePath())
	if err != nil {
		return nil
	}
	var accounts []Account
	if err := json.Unmarshal(data, &accounts); err != nil {
		return nil
	}
	return accounts
}

func saveAccounts(accounts []Account) {
	path := accountsFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Warnf("[GoogleCalendar] failed to create state dir: %v", err)
		return
	}
	data, err := json.MarshalIndent(accounts, "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		log.Warnf("[GoogleCalendar] failed to persist accounts: %v", err)
	}
}
