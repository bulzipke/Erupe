package channelserver

import (
	"reflect"
	"testing"
)

func TestRepoGoocooPartialUpdates(t *testing.T) {
	db := SetupTestDB(t)
	userID := CreateTestUser(t, db, "goocoo_test_user")
	cid := CreateTestCharacter(t, db, userID, "GoocooChar")
	repo := NewGoocooRepository(db)
	t.Cleanup(func() { TeardownTestDB(t, db) })

	check := func(want GoocooSlots) {
		t.Helper()
		got, err := repo.LoadSlots(cid)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("LoadSlots: got %x, want %x, err=%v", got, want, err)
		}
	}

	// Loading a new garden or submitting no changes never creates a row.
	check(GoocooSlots{})
	if err := repo.UpdateSlots(cid, nil); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM goocoo WHERE id=$1)", cid).Scan(&exists); err != nil || exists {
		t.Fatalf("unexpected row: exists=%v err=%v", exists, err)
	}

	if err := repo.UpdateSlots(cid, map[uint32][]byte{0: {1}, 1: {2}, 2: {3}, 3: {4}, 4: {5}}); err != nil {
		t.Fatal(err)
	}
	check(GoocooSlots{{1}, {2}, {3}, {4}, {5}})
	if err := repo.UpdateSlots(cid, map[uint32][]byte{0: nil, 2: {30}, 3: nil}); err != nil {
		t.Fatal(err)
	}
	check(GoocooSlots{nil, {2}, {30}, nil, {5}})
	if err := repo.UpdateSlots(cid, map[uint32][]byte{0: {10}, 1: nil, 4: {50}}); err != nil {
		t.Fatal(err)
	}
	check(GoocooSlots{{10}, nil, {30}, nil, {50}})

	if err := repo.UpdateSlots(cid, map[uint32][]byte{0: nil, 5: {99}}); err == nil {
		t.Fatal("invalid slot index accepted")
	}
	check(GoocooSlots{{10}, nil, {30}, nil, {50}})
}
