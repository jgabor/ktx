package cli

import (
	"fmt"

	dbpkg "github.com/jgabor/ktx/internal/db"
)

// missingIDError explains an ID a command could not use. IDs of every kind look
// alike, so when the ID names something else it says what, and which command
// takes it (usage error). Otherwise the ID does not exist (not found).
func missingIDError(command string, db *dbpkg.DB, id, wanted string) error {
	kind, err := db.FindIDKind(id)
	if err != nil {
		return internalError("%s: %v", command, err)
	}
	var instead string
	switch kind {
	case dbpkg.IDKindToolCall:
		instead = fmt.Sprintf("`ktx read %s` prints its output", id)
	case dbpkg.IDKindSession:
		instead = fmt.Sprintf("`ktx get %s` prints its record", id)
	case dbpkg.IDKindCompressed:
		instead = fmt.Sprintf("`ktx decompress %s` prints the original output", id)
	default:
		return notFoundError("%s: %s %q not found", command, wanted, id)
	}
	return usageError("%s: %q is a %s ID, not a %s ID; %s", command, id, kind, wanted, instead)
}
