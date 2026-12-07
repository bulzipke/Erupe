package channelserver

import (
	"bytes"
	"testing"
	"time"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/mhfcourse"
	"erupe-ce/common/mhfitem"
	"erupe-ce/network/mhfpacket"
)

func TestMonthlyCourseGiftPeriodStart(t *testing.T) {
	zone := time.FixedZone("UTC+9", 9*60*60)
	noon := time.Date(2027, time.January, 1, 12, 0, 0, 0, zone)
	for _, test := range []struct{ now, want time.Time }{
		{noon.Add(-time.Nanosecond), noon.AddDate(0, -1, 0)},
		{noon, noon},
		{noon.AddDate(0, 0, 20), noon},
	} {
		if got := monthlyCourseGiftPeriodStart(test.now); !got.Equal(test.want) {
			t.Errorf("period at %s = %s, want %s", test.now, got, test.want)
		}
	}
}

func TestMonthlyCourseGiftMenuPostgres(t *testing.T) {
	db := SetupTestDB(t)
	userID := CreateTestUser(t, db, "monthly_gift_user")
	first := CreateTestCharacter(t, db, userID, "GiftFirst")
	second := CreateTestCharacter(t, db, userID, "GiftSecond")
	repo := NewStampRepository(db)
	house := NewHouseRepository(db)
	server := createMockServer()
	server.stampRepo = repo
	server.houseRepo = house
	primary := createMockSession(first, server)
	alternate := createMockSession(second, server)
	for _, session := range []*Session{primary, alternate} {
		session.userID = userID
		session.courses = []mhfcourse.Course{{ID: 27}, {ID: 28}}
	}
	// A timestamp from the former handler marked the menu without depositing items.
	db.MustExec(`INSERT INTO stamps(character_id, monthly_hl_claimed) VALUES ($1, now())`, first)
	existing := mhfitem.MHFItemStack{WarehouseID: 123, Item: mhfitem.MHFItem{ItemID: 1}, Quantity: 4}
	if err := house.UpdateWarehouseItemData(first, giftWarehouseIndex, func([]byte) ([]byte, error) {
		return mhfitem.SerializeWarehouseItems([]mhfitem.MHFItemStack{existing}), nil
	}); err != nil {
		t.Fatal(err)
	}
	assertAck := func(session *Session, errorCode, claimed byte) {
		t.Helper()
		select {
		case p := <-session.sendPackets:
			bf := byteframe.NewByteFrameFromBytes(p.data)
			bf.ReadUint16() // Opcode
			var ack mhfpacket.MsgSysAck
			if err := ack.Parse(bf, session.clientContext); err != nil {
				t.Fatal(err)
			}
			if ack.ErrorCode != errorCode || ack.IsBufferResponse || !bytes.Equal(ack.AckData, []byte{0, 0, 0, claimed}) {
				t.Fatalf("unexpected monthly item ACK: %+v", ack)
			}
		default:
			t.Fatal("no monthly item ACK")
		}
	}
	check := func(session *Session, kind, errorCode, claimed byte) {
		t.Helper()
		handleMsgMhfCheckMonthlyItem(session, &mhfpacket.MsgMhfCheckMonthlyItem{AckHandle: 1, Type: kind})
		assertAck(session, errorCode, claimed)
	}
	acquire := func(session *Session, kind, errorCode byte) {
		t.Helper()
		handleMsgMhfAcquireMonthlyItem(session, &mhfpacket.MsgMhfAcquireMonthlyItem{AckHandle: 2, Unk0: kind})
		assertAck(session, errorCode, 0)
	}
	primary.courses = []mhfcourse.Course{{ID: 2}, {ID: 3}}
	check(primary, 1, 1, 0)
	acquire(primary, 1, 1)
	primary.courses = alternate.courses
	check(primary, 1, 0, 0)
	acquire(primary, 1, 0)
	check(alternate, 1, 0, 1)
	acquire(alternate, 1, 1)
	check(alternate, 2, 0, 0)

	db.MustExec(`ALTER TABLE warehouse ADD CONSTRAINT monthly_gift_test_failure CHECK (item10 IS NULL) NOT VALID`)
	defer func() { db.MustExec(`ALTER TABLE warehouse DROP CONSTRAINT IF EXISTS monthly_gift_test_failure`) }()
	acquire(alternate, 2, 1)
	check(alternate, 2, 0, 0)
	db.MustExec(`ALTER TABLE warehouse DROP CONSTRAINT monthly_gift_test_failure`)
	acquire(alternate, 2, 0)
	check(primary, 2, 0, 1)

	assertWarehouse := func(charID uint32, offset int, quantity uint16) {
		t.Helper()
		data, err := house.GetWarehouseItemData(charID, giftWarehouseIndex)
		if err != nil {
			t.Fatal(err)
		}
		items := mhfitem.DeserializeWarehouseItems(data)
		if len(items) != offset+2 || (offset == 1 && items[0] != existing) {
			t.Fatalf("unexpected gift warehouse contents: %+v", items)
		}
		for i, itemID := range []uint16{0x064D, 0x076B} {
			item := items[offset+i]
			if item.Item.ItemID != itemID || item.Quantity != quantity || item.WarehouseID == 0 {
				t.Fatalf("unexpected gift stack: %+v", item)
			}
		}
	}
	assertWarehouse(first, 1, 50)
	assertWarehouse(second, 0, 20)

	period := monthlyCourseGiftPeriodStart(TimeAdjusted())
	next := period.AddDate(0, 1, 0)
	start := make(chan struct{})
	results := make(chan bool, 2)
	for _, charID := range []uint32{first, second} {
		go func() {
			<-start
			granted, err := repo.ClaimMonthlyCourseGift(userID, charID, 27, 50, next)
			if err != nil {
				t.Error(err)
			}
			results <- granted
		}()
	}
	close(start)
	if a, b := <-results, <-results; a == b {
		t.Fatalf("concurrent claims returned %v and %v, want exactly one grant", a, b)
	}
	if granted, err := repo.ClaimMonthlyCourseGift(userID, first, 27, 50, period); err != nil || granted {
		t.Fatalf("prior period claim: granted=%t err=%v", granted, err)
	}
}
