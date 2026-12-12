package channelserver

import (
	"database/sql"
	"errors"
	"fmt"

	"erupe-ce/network/mhfpacket"

	"github.com/jmoiron/sqlx"
)

// GoocooSlots is a single character's garden indexed by the wire slot ID.
type GoocooSlots [mhfpacket.MaxGoocooSlots][]byte

// GoocooRepository centralizes all database access for the goocoo table.
type GoocooRepository struct {
	db *sqlx.DB
}

// NewGoocooRepository creates a new GoocooRepository.
func NewGoocooRepository(db *sqlx.DB) *GoocooRepository {
	return &GoocooRepository{db: db}
}

// LoadSlots reads one consistent snapshot. The first save creates the row.
func (r *GoocooRepository) LoadSlots(charID uint32) (GoocooSlots, error) {
	var slots GoocooSlots
	err := r.db.QueryRow(`SELECT goocoo0, goocoo1, goocoo2, goocoo3, goocoo4
		FROM goocoo WHERE id=$1`, charID).Scan(&slots[0], &slots[1], &slots[2], &slots[3], &slots[4])
	if errors.Is(err, sql.ErrNoRows) {
		return GoocooSlots{}, nil
	}
	return slots, err
}

// UpdateSlots uses presence flags so a partial update can explicitly clear a
// slot without reading or rewriting the other slots from a stale snapshot.
func (r *GoocooRepository) UpdateSlots(charID uint32, changes map[uint32][]byte) error {
	if len(changes) == 0 {
		return nil
	}
	var values [mhfpacket.MaxGoocooSlots]any
	var changed [mhfpacket.MaxGoocooSlots]bool
	for i, data := range changes {
		if i >= mhfpacket.MaxGoocooSlots {
			return fmt.Errorf("invalid goocoo slot index: %d", i)
		}
		changed[i] = true
		if data != nil {
			values[i] = data
		}
	}
	_, err := r.db.Exec(`
		INSERT INTO goocoo (id, goocoo0, goocoo1, goocoo2, goocoo3, goocoo4)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO UPDATE SET
			goocoo0 = CASE WHEN $7  THEN EXCLUDED.goocoo0 ELSE goocoo.goocoo0 END,
			goocoo1 = CASE WHEN $8  THEN EXCLUDED.goocoo1 ELSE goocoo.goocoo1 END,
			goocoo2 = CASE WHEN $9  THEN EXCLUDED.goocoo2 ELSE goocoo.goocoo2 END,
			goocoo3 = CASE WHEN $10 THEN EXCLUDED.goocoo3 ELSE goocoo.goocoo3 END,
			goocoo4 = CASE WHEN $11 THEN EXCLUDED.goocoo4 ELSE goocoo.goocoo4 END`,
		charID, values[0], values[1], values[2], values[3], values[4],
		changed[0], changed[1], changed[2], changed[3], changed[4])
	return err
}
