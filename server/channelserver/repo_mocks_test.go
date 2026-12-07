package channelserver

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// errNotFound is a sentinel for mock repos that simulate "not found".
var errNotFound = errors.New("not found")

// --- mockAchievementRepo ---

type mockAchievementRepo struct {
	scores          [33]int32
	ensureCalled    bool
	ensureErr       error
	getScoresErr    error
	incrementErr    error
	incrementedID   uint8
	displayedLevels []byte
	displayedErr    error
	savedLevels     []byte
	saveLevelsErr   error
}

func (m *mockAchievementRepo) EnsureExists(_ uint32) error {
	m.ensureCalled = true
	return m.ensureErr
}

func (m *mockAchievementRepo) GetAllScores(_ uint32) ([33]int32, error) {
	return m.scores, m.getScoresErr
}

func (m *mockAchievementRepo) IncrementScore(_ uint32, id uint8) error {
	m.incrementedID = id
	return m.incrementErr
}

func (m *mockAchievementRepo) GetDisplayedLevels(_ uint32) ([]byte, error) {
	return m.displayedLevels, m.displayedErr
}

func (m *mockAchievementRepo) SaveDisplayedLevels(_ uint32, levels []byte) error {
	m.savedLevels = levels
	return m.saveLevelsErr
}

// --- mockMailRepo ---

type mockMailRepo struct {
	mails          []Mail
	mailByID       map[int]*Mail
	listErr        error
	getByIDErr     error
	markReadCalled int
	markDeletedID  int
	lockID         int
	lockValue      bool
	itemReceivedID int
	sentMails      []sentMailRecord
	sendErr        error
}

type sentMailRecord struct {
	senderID, recipientID          uint32
	subject, body                  string
	itemID, itemAmount             uint16
	isGuildInvite, isSystemMessage bool
}

func (m *mockMailRepo) GetListForCharacter(_ uint32) ([]Mail, error) {
	return m.mails, m.listErr
}

func (m *mockMailRepo) GetByID(id int) (*Mail, error) {
	if m.getByIDErr != nil {
		return nil, m.getByIDErr
	}
	if mail, ok := m.mailByID[id]; ok {
		return mail, nil
	}
	return nil, errNotFound
}

func (m *mockMailRepo) MarkRead(id int) error {
	m.markReadCalled = id
	return nil
}

func (m *mockMailRepo) MarkDeleted(id int) error {
	m.markDeletedID = id
	return nil
}

func (m *mockMailRepo) SetLocked(id int, locked bool) error {
	m.lockID = id
	m.lockValue = locked
	return nil
}

func (m *mockMailRepo) MarkItemReceived(id int) error {
	m.itemReceivedID = id
	return nil
}

func (m *mockMailRepo) SendMail(senderID, recipientID uint32, subject, body string, itemID, itemAmount uint16, isGuildInvite, isSystemMessage bool) error {
	m.sentMails = append(m.sentMails, sentMailRecord{
		senderID: senderID, recipientID: recipientID,
		subject: subject, body: body,
		itemID: itemID, itemAmount: itemAmount,
		isGuildInvite: isGuildInvite, isSystemMessage: isSystemMessage,
	})
	return m.sendErr
}

// --- mockCharacterRepo ---

type mockCharacterRepo struct {
	ints    map[string]int
	times   map[string]time.Time
	columns map[string][]byte
	strings map[string]string
	bools   map[string]bool

	adjustErr     error
	readErr       error
	saveErr       error
	loadColumnErr error

	// LoadSaveData mock fields
	loadSaveDataID   uint32
	loadSaveDataData []byte
	loadSaveDataNew  bool
	loadSaveDataName string
	loadSaveDataHash []byte
	loadSaveDataErr  error
	loadBackups      []SavedataBackup
	loadBackupsErr   error
	saveAtomicParams []SaveAtomicParams
	saveAtomicErr    error
	divaGCPCharID    uint32
	divaGCPValue     uint32
	divaPactID       uint32
	divaGCPRewardIDs []uint32
	divaGCPSaveErr   error

	// ReadEtcPoints mock fields
	etcBonusQuests uint32
	etcDailyQuests uint32
	etcPromoPoints uint32
	etcPointsErr   error
}

func newMockCharacterRepo() *mockCharacterRepo {
	return &mockCharacterRepo{
		ints:    make(map[string]int),
		times:   make(map[string]time.Time),
		columns: make(map[string][]byte),
		strings: make(map[string]string),
		bools:   make(map[string]bool),
	}
}

func (m *mockCharacterRepo) ReadInt(_ uint32, column string) (int, error) {
	if m.readErr != nil {
		return 0, m.readErr
	}
	return m.ints[column], nil
}

func (m *mockCharacterRepo) AdjustInt(_ uint32, column string, delta int) (int, error) {
	if m.adjustErr != nil {
		return 0, m.adjustErr
	}
	m.ints[column] += delta
	return m.ints[column], nil
}

func (m *mockCharacterRepo) SpendInt(_ uint32, column string, amount int) (int, error) {
	if m.ints[column] < amount {
		return 0, errInsufficientBalance
	}
	m.ints[column] -= amount
	return m.ints[column], nil
}

func (m *mockCharacterRepo) SaveInt(_ uint32, column string, value int) error {
	m.ints[column] = value
	return m.saveErr
}

func (m *mockCharacterRepo) ReadTime(_ uint32, column string, defaultVal time.Time) (time.Time, error) {
	if m.readErr != nil {
		return defaultVal, m.readErr
	}
	if t, ok := m.times[column]; ok {
		return t, nil
	}
	return defaultVal, errNotFound
}

func (m *mockCharacterRepo) SaveTime(_ uint32, column string, value time.Time) error {
	m.times[column] = value
	return m.saveErr
}

func (m *mockCharacterRepo) LoadColumn(_ uint32, column string) ([]byte, error) {
	if m.loadColumnErr != nil {
		return nil, m.loadColumnErr
	}
	return m.columns[column], nil
}
func (m *mockCharacterRepo) SaveColumn(_ uint32, column string, data []byte) error {
	m.columns[column] = data
	return m.saveErr
}
func (m *mockCharacterRepo) GetName(_ uint32) (string, error) {
	if name, ok := m.strings["name"]; ok {
		return name, nil
	}
	return "TestChar", nil
}

func (m *mockCharacterRepo) ListFriends(_ uint32) ([]FriendListEntry, error) { return nil, nil }
func (m *mockCharacterRepo) GetUserID(_ uint32) (uint32, error)              { return 1, nil }
func (m *mockCharacterRepo) UpdateLastLogin(_ uint32, _ int64) error         { return nil }
func (m *mockCharacterRepo) UpdateTimePlayed(_ uint32, _ int) error          { return nil }
func (m *mockCharacterRepo) GetCharIDsByUserID(_ uint32) ([]uint32, error)   { return nil, nil }
func (m *mockCharacterRepo) SaveBool(_ uint32, col string, v bool) error {
	m.bools[col] = v
	return nil
}
func (m *mockCharacterRepo) SaveString(_ uint32, col string, v string) error {
	m.strings[col] = v
	return nil
}
func (m *mockCharacterRepo) ReadBool(_ uint32, col string) (bool, error) { return m.bools[col], nil }
func (m *mockCharacterRepo) ReadString(_ uint32, col string) (string, error) {
	return m.strings[col], nil
}
func (m *mockCharacterRepo) LoadColumnWithDefault(_ uint32, col string, def []byte) ([]byte, error) {
	if d, ok := m.columns[col]; ok {
		return d, nil
	}
	return def, nil
}
func (m *mockCharacterRepo) SetDeleted(_ uint32) error                                { return nil }
func (m *mockCharacterRepo) UpdateDailyCafe(_ uint32, _ time.Time, _, _ uint32) error { return nil }
func (m *mockCharacterRepo) ResetDailyQuests(_ uint32) error                          { return nil }
func (m *mockCharacterRepo) ReadEtcPoints(_ uint32) (uint32, uint32, uint32, error) {
	return m.etcBonusQuests, m.etcDailyQuests, m.etcPromoPoints, m.etcPointsErr
}
func (m *mockCharacterRepo) ClaimDailyCafe(_ uint32, until time.Time, bonus, daily uint32, maximumNP int) (bool, error) {
	if m.readErr != nil {
		return false, m.readErr
	}
	stored, exists := m.times["daily_time"]
	if !exists {
		stored = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if !until.After(stored) {
		return false, nil
	}
	if m.saveErr != nil {
		return false, m.saveErr
	}
	m.ints["netcafe_points"] = min(m.ints["netcafe_points"]+5, maximumNP)
	m.times["daily_time"] = until
	m.etcBonusQuests, m.etcDailyQuests = bonus, daily
	m.ints["bonus_quests"], m.ints["daily_quests"] = int(bonus), int(daily)
	return true, nil
}
func (m *mockCharacterRepo) ReadDailyEtcPoints(_ uint32, now time.Time) (uint32, uint32, uint32, error) {
	if m.readErr != nil {
		return 0, 0, 0, m.readErr
	}
	if m.etcPointsErr != nil {
		return 0, 0, 0, m.etcPointsErr
	}
	stored, exists := m.times["daily_time"]
	if !exists {
		stored = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if now.After(stored) {
		if m.saveErr != nil {
			return 0, 0, 0, m.saveErr
		}
		m.etcBonusQuests, m.etcDailyQuests = 0, 0
		m.ints["bonus_quests"], m.ints["daily_quests"] = 0, 0
	}
	return m.etcBonusQuests, m.etcDailyQuests, m.etcPromoPoints, nil
}
func (m *mockCharacterRepo) AdjustEtcPoint(_ uint32, pointType uint8, delta int16) error {
	columns := []string{"bonus_quests", "daily_quests", "promo_points"}
	if int(pointType) >= len(columns) {
		return nil
	}
	for _, err := range []error{m.readErr, m.saveErr, m.adjustErr} {
		if err != nil {
			return err
		}
	}
	column := columns[pointType]
	value := max(m.ints[column]+int(delta), 0)
	m.ints[column] = value
	switch pointType {
	case 0:
		m.etcBonusQuests = uint32(value)
	case 1:
		m.etcDailyQuests = uint32(value)
	case 2:
		m.etcPromoPoints = uint32(value)
	}
	return nil
}
func (m *mockCharacterRepo) AddCappedNetcafePoints(_ uint32, delta, maximumNP int) error {
	for _, err := range []error{m.readErr, m.saveErr, m.adjustErr} {
		if err != nil {
			return err
		}
	}
	m.ints["netcafe_points"] = min(m.ints["netcafe_points"]+delta, maximumNP)
	return nil
}
func (m *mockCharacterRepo) ResetCafeTime(_ uint32, cafeReset time.Time) error {
	m.ints["cafe_time"] = 0
	m.times["cafe_reset"] = cafeReset
	return nil
}
func (m *mockCharacterRepo) UpdateGuildPostChecked(_ uint32) error { return nil }
func (m *mockCharacterRepo) ReadGuildPostChecked(_ uint32) (time.Time, error) {
	return time.Time{}, nil
}
func (m *mockCharacterRepo) SaveMercenary(_ uint32, _ []byte, _ uint32) error    { return nil }
func (m *mockCharacterRepo) UpdateGCPAndPact(_ uint32, _ uint32, _ uint32) error { return nil }
func (m *mockCharacterRepo) UpdateGCPAndPactWithDivaRewards(charID, gcp, pactID uint32, ids []uint32) error {
	m.divaGCPCharID, m.divaGCPValue, m.divaPactID = charID, gcp, pactID
	m.divaGCPRewardIDs = append([]uint32(nil), ids...)
	return m.divaGCPSaveErr
}
func (m *mockCharacterRepo) FindByRastaID(_ int) (uint32, string, error) { return 0, "", nil }
func (m *mockCharacterRepo) SaveCharacterData(_ uint32, _ []byte, _, _ uint16, _ bool, _ uint8, _ uint16) error {
	return nil
}
func (m *mockCharacterRepo) SaveHouseData(_ uint32, _ []byte, _, _, _, _, _ []byte) error { return nil }
func (m *mockCharacterRepo) LoadSaveData(_ uint32) (uint32, []byte, bool, string, error) {
	return m.loadSaveDataID, m.loadSaveDataData, m.loadSaveDataNew, m.loadSaveDataName, m.loadSaveDataErr
}
func (m *mockCharacterRepo) SaveBackup(_ uint32, _ int, _ []byte) error    { return nil }
func (m *mockCharacterRepo) GetLastBackupTime(_ uint32) (time.Time, error) { return time.Time{}, nil }
func (m *mockCharacterRepo) SaveCharacterDataAtomic(params SaveAtomicParams) error {
	m.saveAtomicParams = append(m.saveAtomicParams, params)
	return m.saveAtomicErr
}
func (m *mockCharacterRepo) LoadSaveDataWithHash(_ uint32) (uint32, []byte, bool, string, []byte, error) {
	return m.loadSaveDataID, m.loadSaveDataData, m.loadSaveDataNew, m.loadSaveDataName, m.loadSaveDataHash, m.loadSaveDataErr
}
func (m *mockCharacterRepo) LoadBackupsByRecency(_ uint32) ([]SavedataBackup, error) {
	return m.loadBackups, m.loadBackupsErr
}

// --- mockGoocooRepo ---

type mockGoocooRepo struct {
	slots        map[uint32][]byte
	ensureCalled bool
	clearCalled  []uint32
	savedSlots   map[uint32][]byte
}

func newMockGoocooRepo() *mockGoocooRepo {
	return &mockGoocooRepo{
		slots:      make(map[uint32][]byte),
		savedSlots: make(map[uint32][]byte),
	}
}

func (m *mockGoocooRepo) EnsureExists(_ uint32) error {
	m.ensureCalled = true
	return nil
}

func (m *mockGoocooRepo) GetSlot(_ uint32, slot uint32) ([]byte, error) {
	if data, ok := m.slots[slot]; ok {
		return data, nil
	}
	return nil, nil
}

func (m *mockGoocooRepo) ClearSlot(_ uint32, slot uint32) error {
	m.clearCalled = append(m.clearCalled, slot)
	delete(m.slots, slot)
	return nil
}

func (m *mockGoocooRepo) SaveSlot(_ uint32, slot uint32, data []byte) error {
	m.savedSlots[slot] = data
	return nil
}

// --- mockGuildRepo ---

type mockGuildRepo struct {
	// Core data
	guild                *Guild
	members              []*GuildMember
	itemBoxData          []byte
	updateItemBoxCalled  bool
	updateItemBoxGuildID uint32

	// Configurable errors
	getErr          error
	getMembersErr   error
	saveErr         error
	saveMemberErr   error
	resignErr       error
	resignResult    uint32
	resignArgs      []uint32
	disbandErr      error
	acceptErr       error
	rejectErr       error
	removeErr       error
	createAppErr    error
	getMemberErr    error
	findReturnErr   error
	addMemberErr    error
	cancelInviteErr error
	arrangeErr      error
	setRecruiterErr error
	hasAppResult    bool
	hasAppErr       error
	hasInviteResult bool
	hasInviteErr    error
	listPostsErr    error
	createPostErr   error
	deletePostErr   error

	// State tracking
	disbandedID          uint32
	removedGuildID       uint32
	removedCharID        uint32
	acceptedGuildID      uint32
	acceptedCharID       uint32
	rejectedGuildID      uint32
	rejectedCharID       uint32
	acceptInviteCharID   uint32
	declineInviteCharID  uint32
	cancelInviteGuildID  uint32
	cancelInviteID       uint32
	arrangeGuildID       uint32
	arrangedCharIDs      []uint32
	setRecruiterCalled   bool
	recruiterGuildID     uint32
	recruiterActorID     uint32
	recruiterCharID      uint32
	recruiterAllowed     bool
	getMembersCalls      int
	getMembersGuildID    uint32
	getMembersApplicants bool
	savedGuild           *Guild
	savedMembers         []*GuildMember
	createdAppArgs       []interface{}
	findReturnCalls      int
	joinReturnCalls      int
	joinReturnCharID     uint32
	joinReturnErr        error
	returnGuildID        uint32
	returnGuildType      uint8
	returnGuildTemplate  string
	addMemberCalls       int
	addedMemberGuildID   uint32
	addedMemberCharID    uint32
	createdPost          []interface{}
	deletedPostGuildID   uint32
	deletedPostID        uint32
	updatedPostGuildID   uint32
	updatedPostID        uint32
	updatedStampGuildID  uint32
	updatedStampPostID   uint32
	updatedStampID       uint32
	likedPostGuildID     uint32
	likedPostID          uint32
	setLikedPostGuildID  uint32
	setLikedPostID       uint32

	// Alliance
	alliance              *GuildAlliance
	getAllianceErr        error
	createAllianceErr     error
	deleteAllianceErr     error
	removeAllyErr         error
	setAllianceRecruitErr error
	deletedAllianceID     uint32
	removedAllyArgs       []uint32
	allianceRecruitingSet *bool
	createAllianceGuildID uint32
	createAllianceActorID uint32

	// Cooking
	meals          []*GuildMeal
	listMealsErr   error
	createdMealID  uint32
	createMealErr  error
	updateMealErr  error
	updateMealArgs []uint32

	// Adventure
	adventures      []GuildAdventure
	listAdvErr      error
	createAdvErr    error
	collectAdvID    uint32
	chargeAdvID     uint32
	chargeAdvAmount uint32
	collectAdvArgs  []uint32
	chargeAdvArgs   []uint32

	// Treasure hunt
	pendingHunt    *TreasureHunt
	guildHunts     []*TreasureHunt
	listHuntsErr   error
	acquireHuntID  uint32
	reportHuntID   uint32
	collectHuntID  uint32
	claimHuntID    uint32
	createHuntErr  error
	secureHuntArgs []uint32

	// Hunt data
	guildKills      []*GuildKill
	listKillsErr    error
	countKills      int
	countKillsErr   error
	claimBoxCalled  bool
	weeklyBonusArgs []uint32

	// Data
	membership        *GuildMember
	memberships       map[uint32]*GuildMember
	membershipQueries []uint32
	application       *GuildApplication
	posts             []*MessageBoardPost
}

func (m *mockGuildRepo) GetByID(guildID uint32) (*Guild, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	if m.guild != nil && m.guild.ID == guildID {
		return m.guild, nil
	}
	return nil, errNotFound
}

func (m *mockGuildRepo) GetByCharID(_ uint32) (*Guild, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	return m.guild, nil
}

func (m *mockGuildRepo) GetMembers(guildID uint32, applicants bool) ([]*GuildMember, error) {
	m.getMembersCalls++
	m.getMembersGuildID = guildID
	m.getMembersApplicants = applicants
	if m.getMembersErr != nil {
		return nil, m.getMembersErr
	}
	return m.members, nil
}

func (m *mockGuildRepo) GetCharacterMembership(charID uint32) (*GuildMember, error) {
	m.membershipQueries = append(m.membershipQueries, charID)
	if m.getMemberErr != nil {
		return nil, m.getMemberErr
	}
	if m.memberships != nil {
		return m.memberships[charID], nil
	}
	return m.membership, nil
}

func (m *mockGuildRepo) Save(guild *Guild) error {
	m.savedGuild = guild
	return m.saveErr
}

func (m *mockGuildRepo) SaveMember(member *GuildMember) error {
	m.savedMembers = append(m.savedMembers, member)
	return m.saveMemberErr
}

func (m *mockGuildRepo) ResignLeadership(guildID, actorCharID uint32) (uint32, error) {
	m.resignArgs = []uint32{guildID, actorCharID}
	return m.resignResult, m.resignErr
}

func (m *mockGuildRepo) SetAvoidLeadership(guildID, charID uint32, avoid bool) error {
	if m.saveMemberErr != nil {
		return m.saveMemberErr
	}
	if m.membership != nil {
		m.membership.AvoidLeadership = avoid
	}
	return nil
}

func (m *mockGuildRepo) Disband(guildID uint32) error {
	m.disbandedID = guildID
	return m.disbandErr
}

func (m *mockGuildRepo) RemoveCharacter(guildID, charID uint32) error {
	m.removedGuildID = guildID
	m.removedCharID = charID
	return m.removeErr
}

func (m *mockGuildRepo) AcceptApplication(guildID, charID uint32) error {
	m.acceptedGuildID = guildID
	m.acceptedCharID = charID
	return m.acceptErr
}

func (m *mockGuildRepo) RejectApplication(guildID, charID uint32) error {
	m.rejectedGuildID = guildID
	m.rejectedCharID = charID
	return m.rejectErr
}

func (m *mockGuildRepo) CreateApplication(guildID, charID, actorID uint32, appType GuildApplicationType) error {
	m.createdAppArgs = []interface{}{guildID, charID, actorID, appType}
	return m.createAppErr
}

func (m *mockGuildRepo) HasApplication(_, _ uint32) (bool, error) {
	return m.hasAppResult, m.hasAppErr
}

func (m *mockGuildRepo) GetApplication(_, _ uint32, _ GuildApplicationType) (*GuildApplication, error) {
	return m.application, nil
}

func (m *mockGuildRepo) ListPosts(_ uint32, _ int) ([]*MessageBoardPost, error) {
	if m.listPostsErr != nil {
		return nil, m.listPostsErr
	}
	return m.posts, nil
}

func (m *mockGuildRepo) CreatePost(guildID, authorID, stampID uint32, postType int, title, body string, maxPosts int) error {
	m.createdPost = []interface{}{guildID, authorID, stampID, postType, title, body, maxPosts}
	return m.createPostErr
}

func (m *mockGuildRepo) DeletePost(guildID, postID uint32) error {
	m.deletedPostGuildID = guildID
	m.deletedPostID = postID
	return m.deletePostErr
}

func (m *mockGuildRepo) GetAllianceByID(_ uint32) (*GuildAlliance, error) {
	return m.alliance, m.getAllianceErr
}

func (m *mockGuildRepo) CreateAlliance(_ string, _ uint32) error {
	return m.createAllianceErr
}

func (m *mockGuildRepo) CreateAllianceForMember(_ string, guildID, actorCharID uint32) error {
	m.createAllianceGuildID = guildID
	m.createAllianceActorID = actorCharID
	return m.createAllianceErr
}

func (m *mockGuildRepo) DeleteAlliance(id uint32) error {
	m.deletedAllianceID = id
	return m.deleteAllianceErr
}

func (m *mockGuildRepo) SetAllianceRecruiting(_ uint32, recruiting bool) error {
	m.allianceRecruitingSet = &recruiting
	return m.setAllianceRecruitErr
}

func (m *mockGuildRepo) ApplyToAlliance(_, _, _ uint32) error { return nil }

func (m *mockGuildRepo) DecideAllianceApplication(_, _, _, _ uint32, _ bool) error { return nil }

func (m *mockGuildRepo) GetPendingAllianceID(_ uint32) (uint32, error) { return 0, nil }

func (m *mockGuildRepo) ListAllianceApplicants(_ uint32) ([]Guild, error) { return nil, nil }

func (m *mockGuildRepo) RemoveGuildFromAlliance(allyID, guildID, sub1, sub2 uint32) error {
	m.removedAllyArgs = []uint32{allyID, guildID, sub1, sub2}
	return m.removeAllyErr
}

func (m *mockGuildRepo) LeaveAlliance(allyID, guildID, actorCharID uint32) error {
	m.removedAllyArgs = []uint32{allyID, guildID, actorCharID}
	return m.removeAllyErr
}

func (m *mockGuildRepo) KickGuildFromAlliance(allyID, guildID, actorCharID uint32) error {
	m.removedAllyArgs = []uint32{allyID, guildID, actorCharID}
	return m.removeAllyErr
}

func (m *mockGuildRepo) ListMeals(_ uint32) ([]*GuildMeal, error) {
	return m.meals, m.listMealsErr
}

func (m *mockGuildRepo) CreateMeal(_, _, _ uint32, _ time.Time) (uint32, error) {
	return m.createdMealID, m.createMealErr
}

func (m *mockGuildRepo) CreateMealForGuild(guildID, actorCharID, mealID, level uint32, _ time.Time) (uint32, error) {
	m.updateMealArgs = []uint32{guildID, actorCharID, 0, mealID, level}
	return m.createdMealID, m.createMealErr
}

func (m *mockGuildRepo) UpdateMeal(_, _, _ uint32, _ time.Time) error {
	return m.updateMealErr
}

func (m *mockGuildRepo) UpdateMealForGuild(guildID, actorCharID, mealID, newMealID, level uint32, _ time.Time) error {
	m.updateMealArgs = []uint32{guildID, actorCharID, mealID, newMealID, level}
	return m.updateMealErr
}

func (m *mockGuildRepo) ListVisibleAdventures(_ uint32, _ int64) ([]GuildAdventure, error) {
	return m.adventures, m.listAdvErr
}

func (m *mockGuildRepo) CreateAdventure(_, _ uint32, _, _ int64) error {
	return m.createAdvErr
}

func (m *mockGuildRepo) CreateAdventureForGuild(_, _, _ uint32, _, _ int64) error {
	return m.createAdvErr
}

func (m *mockGuildRepo) CreateAdventureWithCharge(_, _, _ uint32, _, _ int64) error {
	return m.createAdvErr
}

func (m *mockGuildRepo) CreateAdventureWithChargeForGuild(_, _, _, _ uint32, _, _ int64) error {
	return m.createAdvErr
}

func (m *mockGuildRepo) CollectAdventure(id uint32, _ uint32) error {
	m.collectAdvID = id
	return nil
}

func (m *mockGuildRepo) CollectAdventureForGuild(guildID, id, charID uint32) error {
	m.collectAdvID = id
	m.collectAdvArgs = []uint32{guildID, id, charID}
	return nil
}

func (m *mockGuildRepo) ChargeAdventure(id uint32, amount uint32) error {
	m.chargeAdvID = id
	m.chargeAdvAmount = amount
	return nil
}

func (m *mockGuildRepo) ChargeAdventureForGuild(guildID, id, charID, amount uint32) error {
	m.chargeAdvID = id
	m.chargeAdvAmount = amount
	m.chargeAdvArgs = []uint32{guildID, id, charID, amount}
	return nil
}

func (m *mockGuildRepo) GetPendingHunt(_ uint32) (*TreasureHunt, error) {
	return m.pendingHunt, nil
}

func (m *mockGuildRepo) ListGuildHunts(_, _ uint32) ([]*TreasureHunt, error) {
	return m.guildHunts, m.listHuntsErr
}

func (m *mockGuildRepo) CreateHunt(_, _, _, _ uint32, _ []byte, _ string) error {
	return m.createHuntErr
}

func (m *mockGuildRepo) CreateHuntForGuild(_, _, _, _ uint32, _ []byte, _ string) error {
	return m.createHuntErr
}

func (m *mockGuildRepo) AcquireHunt(id uint32) error {
	m.acquireHuntID = id
	return nil
}

func (m *mockGuildRepo) AcquireHuntForGuild(guildID, id, actorCharID uint32) error {
	m.acquireHuntID = id
	m.secureHuntArgs = []uint32{guildID, id, actorCharID}
	return nil
}

func (m *mockGuildRepo) RegisterHuntReport(id, _ uint32) error {
	m.reportHuntID = id
	return nil
}

func (m *mockGuildRepo) RegisterHuntReportForGuild(guildID, id, charID uint32) error {
	m.reportHuntID = id
	m.secureHuntArgs = []uint32{guildID, id, charID}
	return nil
}

func (m *mockGuildRepo) CollectHunt(id uint32) error {
	m.collectHuntID = id
	return nil
}

func (m *mockGuildRepo) CollectHuntForGuild(guildID, id, actorCharID uint32) error {
	m.collectHuntID = id
	m.secureHuntArgs = []uint32{guildID, id, actorCharID}
	return nil
}

func (m *mockGuildRepo) ClaimHuntReward(id, _ uint32) error {
	m.claimHuntID = id
	return nil
}

func (m *mockGuildRepo) ClaimHuntRewardForGuild(guildID, id, charID uint32) error {
	m.claimHuntID = id
	m.secureHuntArgs = []uint32{guildID, id, charID}
	return nil
}

func (m *mockGuildRepo) ClaimHuntBox(_ uint32, _ time.Time) error {
	m.claimBoxCalled = true
	return nil
}

func (m *mockGuildRepo) ListGuildKills(_, _ uint32) ([]*GuildKill, error) {
	return m.guildKills, m.listKillsErr
}

func (m *mockGuildRepo) CountGuildKills(_, _ uint32) (int, error) {
	return m.countKills, m.countKillsErr
}

// No-op stubs for remaining GuildRepo interface methods.
func (m *mockGuildRepo) ListAll() ([]*Guild, error)                                   { return nil, nil }
func (m *mockGuildRepo) Create(_ uint32, _ string) (int32, error)                     { return 0, nil }
func (m *mockGuildRepo) CreateInviteWithMail(_, _, _, _, _ uint32, _, _ string) error { return nil }
func (m *mockGuildRepo) HasInvite(_, _ uint32) (bool, error) {
	return m.hasInviteResult, m.hasInviteErr
}
func (m *mockGuildRepo) CancelInvite(guildID, inviteID uint32) error {
	m.cancelInviteGuildID = guildID
	m.cancelInviteID = inviteID
	return m.cancelInviteErr
}
func (m *mockGuildRepo) AcceptInvite(_, charID uint32) error {
	m.acceptInviteCharID = charID
	return m.acceptErr
}
func (m *mockGuildRepo) DeclineInvite(_, charID uint32) error {
	m.declineInviteCharID = charID
	return m.rejectErr
}
func (m *mockGuildRepo) ArrangeCharacters(guildID uint32, charIDs []uint32) error {
	m.arrangeGuildID = guildID
	m.arrangedCharIDs = append([]uint32(nil), charIDs...)
	return m.arrangeErr
}
func (m *mockGuildRepo) GetItemBox(_ uint32) ([]byte, error) { return m.itemBoxData, nil }
func (m *mockGuildRepo) SaveItemBox(_ uint32, data []byte) error {
	m.itemBoxData = append([]byte(nil), data...)
	return nil
}
func (m *mockGuildRepo) UpdateItemBox(guildID uint32, mutate func([]byte) []byte) error {
	m.updateItemBoxCalled = true
	m.updateItemBoxGuildID = guildID
	m.itemBoxData = append([]byte(nil), mutate(m.itemBoxData)...)
	return nil
}
func (m *mockGuildRepo) SetRecruiting(_ uint32, _ bool) error    { return nil }
func (m *mockGuildRepo) SetPugiOutfits(_ uint32, _ uint32) error { return nil }
func (m *mockGuildRepo) SetRecruiter(guildID, actorCharID, charID uint32, allowed bool) error {
	m.setRecruiterCalled = true
	m.recruiterGuildID = guildID
	m.recruiterActorID = actorCharID
	m.recruiterCharID = charID
	m.recruiterAllowed = allowed
	return m.setRecruiterErr
}
func (m *mockGuildRepo) AddMemberDailyRP(_ uint32, _ uint16) error          { return nil }
func (m *mockGuildRepo) ExchangeEventRP(_ uint32, _ uint16) (uint32, error) { return 0, nil }
func (m *mockGuildRepo) AddRankRP(_ uint32, _ uint16) error                 { return nil }
func (m *mockGuildRepo) AddEventRP(_ uint32, _ uint16) error                { return nil }
func (m *mockGuildRepo) GetRoomRP(_ uint32) (uint16, error)                 { return 0, nil }
func (m *mockGuildRepo) SetRoomRP(_ uint32, _ uint16) error                 { return nil }
func (m *mockGuildRepo) AddRoomRP(_ uint32, _ uint16) error                 { return nil }
func (m *mockGuildRepo) SetRoomExpiry(_ uint32, _ time.Time) error          { return nil }
func (m *mockGuildRepo) UpdatePost(guildID, postID uint32, _, _ string) error {
	m.updatedPostGuildID = guildID
	m.updatedPostID = postID
	return nil
}
func (m *mockGuildRepo) UpdatePostStamp(guildID, postID, stampID uint32) error {
	m.updatedStampGuildID = guildID
	m.updatedStampPostID = postID
	m.updatedStampID = stampID
	return nil
}
func (m *mockGuildRepo) GetPostLikedBy(guildID, postID uint32) (string, error) {
	m.likedPostGuildID = guildID
	m.likedPostID = postID
	return "", nil
}
func (m *mockGuildRepo) SetPostLikedBy(guildID, postID uint32, _ string) error {
	m.setLikedPostGuildID = guildID
	m.setLikedPostID = postID
	return nil
}
func (m *mockGuildRepo) CountNewPosts(_ uint32, _ time.Time) (int, error)          { return 0, nil }
func (m *mockGuildRepo) ListAlliances() ([]*GuildAlliance, error)                  { return nil, nil }
func (m *mockGuildRepo) ClearTreasureHunt(_ uint32) error                          { return nil }
func (m *mockGuildRepo) InsertKillLog(_ uint32, _ int, _ uint8, _ time.Time) error { return nil }
func (m *mockGuildRepo) ListInvites(_ uint32) ([]*GuildInvite, error)              { return nil, nil }
func (m *mockGuildRepo) RolloverDailyRP(_ uint32, _ time.Time) error               { return nil }
func (m *mockGuildRepo) AddWeeklyBonusUsers(_ uint32, _ uint8) error               { return nil }
func (m *mockGuildRepo) AddWeeklyBonusUsersForMember(guildID, actorCharID uint32, numUsers uint8) error {
	m.weeklyBonusArgs = []uint32{guildID, actorCharID, uint32(numUsers)}
	return nil
}
func (m *mockGuildRepo) FindOrCreateReturnGuild(returnType uint8, nameTemplate string) (uint32, error) {
	m.findReturnCalls++
	m.returnGuildType, m.returnGuildTemplate = returnType, nameTemplate
	id := m.returnGuildID
	if id == 0 {
		id = 1
	}
	return id, m.findReturnErr
}

func (m *mockGuildRepo) JoinReturnGuild(charID uint32, returnType uint8, nameTemplate string) (uint32, error) {
	m.joinReturnCalls++
	m.joinReturnCharID = charID
	m.returnGuildType, m.returnGuildTemplate = returnType, nameTemplate
	id := m.returnGuildID
	if id == 0 {
		id = 1
	}
	return id, m.joinReturnErr
}
func (m *mockGuildRepo) AddMember(guildID, charID uint32) error {
	m.addMemberCalls++
	m.addedMemberGuildID, m.addedMemberCharID = guildID, charID
	return m.addMemberErr
}

// --- mockUserRepoForItems ---

type mockUserRepoForItems struct {
	itemBoxData []byte
	itemBoxErr  error
	setData     []byte
}

func (m *mockUserRepoForItems) GetItemBox(_ uint32) ([]byte, error) {
	return m.itemBoxData, m.itemBoxErr
}

func (m *mockUserRepoForItems) SetItemBox(_ uint32, data []byte) error {
	m.setData = data
	return nil
}

// UpdateItemBox mirrors the real repository's contract: mutate sees the currently
// stored bytes and its result becomes the new stored value.
func (m *mockUserRepoForItems) UpdateItemBox(_ uint32, mutate func(current []byte) []byte) error {
	if m.itemBoxErr != nil {
		return m.itemBoxErr
	}
	m.setData = mutate(m.itemBoxData)
	m.itemBoxData = m.setData
	return nil
}

// Stub all other UserRepo methods.
func (m *mockUserRepoForItems) GetGachaPoints(_ uint32) (uint32, uint32, uint32, error) {
	return 0, 0, 0, nil
}
func (m *mockUserRepoForItems) GetTrialCoins(_ uint32) (uint16, error)        { return 0, nil }
func (m *mockUserRepoForItems) DeductTrialCoins(_ uint32, _ uint32) error     { return nil }
func (m *mockUserRepoForItems) DeductPremiumCoins(_ uint32, _ uint32) error   { return nil }
func (m *mockUserRepoForItems) AddPremiumCoins(_ uint32, _ uint32) error      { return nil }
func (m *mockUserRepoForItems) DeductGachaCoins(_, _, _ uint32) error         { return nil }
func (m *mockUserRepoForItems) AddTrialCoins(_ uint32, _ uint32) error        { return nil }
func (m *mockUserRepoForItems) DeductFrontierPoints(_ uint32, _ uint32) error { return nil }
func (m *mockUserRepoForItems) AddFrontierPoints(_ uint32, _ uint32) error    { return nil }
func (m *mockUserRepoForItems) AdjustFrontierPointsDeduct(_ uint32, _ int) (uint32, error) {
	return 0, nil
}
func (m *mockUserRepoForItems) AdjustFrontierPointsCredit(_ uint32, _ int) (uint32, error) {
	return 0, nil
}
func (m *mockUserRepoForItems) AddFrontierPointsFromGacha(_ uint32, _ uint32, _ uint8) error {
	return nil
}
func (m *mockUserRepoForItems) GetRights(_ uint32) (uint32, error)              { return 0, nil }
func (m *mockUserRepoForItems) SetRights(_ uint32, _ uint32) error              { return nil }
func (m *mockUserRepoForItems) IsOp(_ uint32) (bool, error)                     { return false, nil }
func (m *mockUserRepoForItems) SetLastCharacter(_ uint32, _ uint32) error       { return nil }
func (m *mockUserRepoForItems) GetTimer(_ uint32) (bool, error)                 { return false, nil }
func (m *mockUserRepoForItems) SetTimer(_ uint32, _ bool) error                 { return nil }
func (m *mockUserRepoForItems) CountByPSNID(_ string) (int, error)              { return 0, nil }
func (m *mockUserRepoForItems) SetPSNID(_ uint32, _ string) error               { return nil }
func (m *mockUserRepoForItems) GetDiscordToken(_ uint32) (string, error)        { return "", nil }
func (m *mockUserRepoForItems) SetDiscordToken(_ uint32, _ string) error        { return nil }
func (m *mockUserRepoForItems) LinkDiscord(_ string, _ string) (string, error)  { return "", nil }
func (m *mockUserRepoForItems) SetPasswordByDiscordID(_ string, _ []byte) error { return nil }
func (m *mockUserRepoForItems) GetByIDAndUsername(_ uint32) (uint32, string, error) {
	return 0, "", nil
}
func (m *mockUserRepoForItems) BanUser(_ uint32, _ *time.Time) error { return nil }
func (m *mockUserRepoForItems) GetLanguage(_ uint32) (string, error) { return "", nil }
func (m *mockUserRepoForItems) SetLanguage(_ uint32, _ string) error { return nil }

// --- mockStampRepoForItems ---

type mockStampRepoForItems struct {
	claimDaily     func(uint32, string, time.Time) (uint16, uint16, bool, error)
	exchangeResult [2]uint16
	exchangeErr    error
	yearlyResult   [2]uint16
	yearlyErr      error

	// Monthly item fields
	monthlyClaimed         time.Time
	monthlyClaimedErr      error
	monthlySetCalled       bool
	monthlySetType         string
	hasMonthlyCourseGift   func(uint32, uint16, time.Time) (bool, error)
	claimMonthlyCourseGift func(uint32, uint32, uint16, uint16, time.Time) (bool, error)
}

func (m *mockStampRepoForItems) ClaimDaily(charID uint32, kind string, periodStart time.Time) (uint16, uint16, bool, error) {
	return m.claimDaily(charID, kind, periodStart)
}

func (m *mockStampRepoForItems) ExchangeYearly(_ uint32) (uint16, uint16, error) {
	return m.yearlyResult[0], m.yearlyResult[1], m.yearlyErr
}

func (m *mockStampRepoForItems) Exchange(_ uint32, _ string) (uint16, uint16, error) {
	return m.exchangeResult[0], m.exchangeResult[1], m.exchangeErr
}

func (m *mockStampRepoForItems) GetMonthlyClaimed(_ uint32, _ string) (time.Time, error) {
	return m.monthlyClaimed, m.monthlyClaimedErr
}

func (m *mockStampRepoForItems) SetMonthlyClaimed(_ uint32, monthlyType string, _ time.Time) error {
	m.monthlySetCalled = true
	m.monthlySetType = monthlyType
	return nil
}

func (m *mockStampRepoForItems) HasMonthlyCourseGift(userID uint32, courseID uint16, periodStart time.Time) (bool, error) {
	return m.hasMonthlyCourseGift(userID, courseID, periodStart)
}

func (m *mockStampRepoForItems) ClaimMonthlyCourseGift(userID, charID uint32, courseID, quantity uint16, periodStart time.Time) (bool, error) {
	return m.claimMonthlyCourseGift(userID, charID, courseID, quantity, periodStart)
}

// --- mockHouseRepoForItems ---

type mockHouseRepoForItems struct {
	warehouseItems map[uint8][]byte
	setData        map[uint8][]byte
	setErr         error
}

func newMockHouseRepoForItems() *mockHouseRepoForItems {
	return &mockHouseRepoForItems{
		warehouseItems: make(map[uint8][]byte),
		setData:        make(map[uint8][]byte),
	}
}

func (m *mockHouseRepoForItems) GetWarehouseItemData(_ uint32, index uint8) ([]byte, error) {
	return m.warehouseItems[index], nil
}

func (m *mockHouseRepoForItems) UpdateWarehouseItemData(_ uint32, index uint8, update func([]byte) ([]byte, error)) error {
	data, err := update(m.warehouseItems[index])
	if err != nil {
		return err
	}
	m.setData[index] = data
	return m.setErr
}

func (m *mockHouseRepoForItems) InitializeWarehouse(_ uint32) error { return nil }

// Stub all other HouseRepo methods.
func (m *mockHouseRepoForItems) UpdateInterior(_ uint32, _ []byte) error { return nil }
func (m *mockHouseRepoForItems) GetHouseByCharID(_ uint32) (HouseData, error) {
	return HouseData{}, nil
}
func (m *mockHouseRepoForItems) SearchHousesByName(_ string) ([]HouseData, error)   { return nil, nil }
func (m *mockHouseRepoForItems) UpdateHouseState(_ uint32, _ uint8, _ string) error { return nil }
func (m *mockHouseRepoForItems) GetHouseAccess(_ uint32) (uint8, string, error)     { return 0, "", nil }
func (m *mockHouseRepoForItems) GetHouseContents(_ uint32) ([]byte, []byte, []byte, []byte, []byte, []byte, []byte, error) {
	return nil, nil, nil, nil, nil, nil, nil, nil
}
func (m *mockHouseRepoForItems) GetMission(_ uint32) ([]byte, error)    { return nil, nil }
func (m *mockHouseRepoForItems) UpdateMission(_ uint32, _ []byte) error { return nil }
func (m *mockHouseRepoForItems) GetWarehouseNames(_ uint32) ([10]string, [10]string, error) {
	return [10]string{}, [10]string{}, nil
}
func (m *mockHouseRepoForItems) RenameWarehouseBox(_ uint32, _ uint8, _ uint8, _ string) error {
	return nil
}
func (m *mockHouseRepoForItems) GetWarehouseEquipData(_ uint32, _ uint8) ([]byte, error) {
	return nil, nil
}
func (m *mockHouseRepoForItems) SetWarehouseEquipData(_ uint32, _ uint8, _ []byte) error { return nil }
func (m *mockHouseRepoForItems) GetTitles(_ uint32) ([]Title, error)                     { return nil, nil }
func (m *mockHouseRepoForItems) AcquireTitle(_ uint16, _ uint32) error                   { return nil }

// --- mockSessionRepo ---

type mockSessionRepo struct {
	validateErr error
	bindErr     error
	clearErr    error
	updateErr   error

	boundToken   string
	clearedToken string
}

func (m *mockSessionRepo) ValidateLoginToken(_ string, _ uint32, _ uint32) error {
	return m.validateErr
}
func (m *mockSessionRepo) BindSession(token string, _ uint16, _ uint32) error {
	m.boundToken = token
	return m.bindErr
}
func (m *mockSessionRepo) ClearSession(token string) error {
	m.clearedToken = token
	return m.clearErr
}
func (m *mockSessionRepo) UpdatePlayerCount(_ uint16, _ int) error { return m.updateErr }

// --- mockGachaRepo ---

type mockGachaRepo struct {
	recordedPlays []struct {
		id    uint32
		draws int
	}
	recordPlayErr error
	// GetEntryForTransaction
	txItemType   uint8
	txItemNumber uint16
	txRolls      int
	txErr        error

	// GetRewardPool
	rewardPool    []GachaEntry
	rewardPoolErr error

	// GetItemsForEntry
	entryItems    map[uint32][]GachaItem
	entryItemsErr error

	// GetGuaranteedItems
	guaranteedItems []GachaItem

	// Stepup
	stepupStep    uint8
	stepupTime    time.Time
	stepupErr     error
	hasEntryType  bool
	deletedStepup bool
	insertedStep  uint8

	// Box
	boxEntryIDs    []uint32
	boxEntryIDsErr error
	insertedBoxIDs []uint32
	deletedBox     bool
	oneTimeBox     bool
	oneTimeBoxErr  error

	// Shop
	gachas        []Gacha
	listShopErr   error
	shopType      int
	allEntries    []GachaEntry
	allEntriesErr error
	weightDivisor float64
}

func (m *mockGachaRepo) RecordPlay(id uint32, draws int) error {
	m.recordedPlays = append(m.recordedPlays, struct {
		id    uint32
		draws int
	}{id, draws})
	return m.recordPlayErr
}
func (m *mockGachaRepo) GetEntryForTransaction(_ uint32, _ uint8) (uint8, uint16, int, error) {
	itemType := m.txItemType
	if itemType == 0 {
		// Tests that do not set a cost pay zenny, which the client pays
		// from the save, so transact deducts nothing.
		itemType = gachaItemTypeZenny
	}
	return itemType, m.txItemNumber, m.txRolls, m.txErr
}
func (m *mockGachaRepo) GetRewardPool(_ uint32) ([]GachaEntry, error) {
	return m.rewardPool, m.rewardPoolErr
}
func (m *mockGachaRepo) GetItemsForEntry(entryID uint32) ([]GachaItem, error) {
	if m.entryItemsErr != nil {
		return nil, m.entryItemsErr
	}
	if m.entryItems != nil {
		return m.entryItems[entryID], nil
	}
	return nil, nil
}
func (m *mockGachaRepo) GetGuaranteedItems(_ uint8, _ uint32) ([]GachaItem, error) {
	return m.guaranteedItems, nil
}
func (m *mockGachaRepo) GetStepupStep(_ uint32, _ uint32) (uint8, error) {
	return m.stepupStep, m.stepupErr
}
func (m *mockGachaRepo) GetStepupWithTime(_ uint32, _ uint32) (uint8, time.Time, error) {
	return m.stepupStep, m.stepupTime, m.stepupErr
}
func (m *mockGachaRepo) HasEntryType(_ uint32, _ uint8) (bool, error) {
	return m.hasEntryType, nil
}
func (m *mockGachaRepo) DeleteStepup(_ uint32, _ uint32) error {
	m.deletedStepup = true
	return nil
}
func (m *mockGachaRepo) InsertStepup(_ uint32, step uint8, _ uint32) error {
	m.insertedStep = step
	return nil
}
func (m *mockGachaRepo) GetBoxEntryIDs(_ uint32, _ uint32) ([]uint32, error) {
	return m.boxEntryIDs, m.boxEntryIDsErr
}

// GetBoxDrawCounts counts boxEntryIDs (one element per drawn ball) by entry.
func (m *mockGachaRepo) GetBoxDrawCounts(_ uint32, _ uint32) ([]BoxDrawCount, error) {
	if m.boxEntryIDsErr != nil {
		return nil, m.boxEntryIDsErr
	}
	var counts []BoxDrawCount
	for _, id := range m.boxEntryIDs {
		found := false
		for i := range counts {
			if counts[i].EntryID == id {
				counts[i].Count++
				found = true
				break
			}
		}
		if !found {
			counts = append(counts, BoxDrawCount{EntryID: id, Count: 1})
		}
	}
	return counts, nil
}
func (m *mockGachaRepo) IsOneTimeBox(_ uint32) (bool, error) {
	return m.oneTimeBox, m.oneTimeBoxErr
}
func (m *mockGachaRepo) InsertBoxEntry(_ uint32, entryID uint32, _ uint32) error {
	m.insertedBoxIDs = append(m.insertedBoxIDs, entryID)
	return nil
}
func (m *mockGachaRepo) DeleteBoxEntries(_ uint32, _ uint32) error {
	m.deletedBox = true
	return nil
}
func (m *mockGachaRepo) ListShop() ([]Gacha, error)        { return m.gachas, m.listShopErr }
func (m *mockGachaRepo) GetShopType(_ uint32) (int, error) { return m.shopType, nil }
func (m *mockGachaRepo) GetAllEntries(_ uint32) ([]GachaEntry, error) {
	return m.allEntries, m.allEntriesErr
}
func (m *mockGachaRepo) GetWeightDivisor(_ uint32) (float64, error) { return m.weightDivisor, nil }

// --- mockShopRepo ---

type mockShopRepo struct {
	shopItems       []ShopItem
	shopItemsErr    error
	purchases       []shopPurchaseRecord
	recordErr       error
	fpointQuantity  int
	fpointValue     int
	fpointItemErr   error
	fpointExchanges []FPointExchange
}

type shopPurchaseRecord struct {
	charID, itemHash, quantity uint32
}

func (m *mockShopRepo) GetShopItems(_ uint8, _ uint32, _ uint32) ([]ShopItem, error) {
	return m.shopItems, m.shopItemsErr
}
func (m *mockShopRepo) RecordPurchase(charID, itemHash, quantity uint32) error {
	m.purchases = append(m.purchases, shopPurchaseRecord{charID, itemHash, quantity})
	return m.recordErr
}
func (m *mockShopRepo) GetFpointItem(_ uint32) (int, int, error) {
	return m.fpointQuantity, m.fpointValue, m.fpointItemErr
}
func (m *mockShopRepo) GetFpointExchangeList() ([]FPointExchange, error) {
	return m.fpointExchanges, nil
}

// --- mockUserRepoGacha (UserRepo with configurable gacha fields) ---

type mockUserRepoGacha struct {
	mockUserRepoForItems

	gachaFP, gachaGP, gachaGT uint32
	trialCoins                uint16
	deductTrialErr            error
	deductPremiumErr          error
	deductFPErr               error
	addFPFromGachaErr         error
	deductGachaCoinsErr       error
	gachaCoinDebits           [][2]uint32

	fpDeductBalance uint32
	fpDeductErr     error
	fpCreditBalance uint32
	fpCreditErr     error

	setLastCharErr error
	rights         uint32
	rightsErr      error
}

func (m *mockUserRepoGacha) GetGachaPoints(_ uint32) (uint32, uint32, uint32, error) {
	return m.gachaFP, m.gachaGP, m.gachaGT, nil
}
func (m *mockUserRepoGacha) GetTrialCoins(_ uint32) (uint16, error)    { return m.trialCoins, nil }
func (m *mockUserRepoGacha) DeductTrialCoins(_ uint32, _ uint32) error { return m.deductTrialErr }
func (m *mockUserRepoGacha) DeductPremiumCoins(_ uint32, _ uint32) error {
	return m.deductPremiumErr
}
func (m *mockUserRepoGacha) DeductFrontierPoints(_ uint32, _ uint32) error { return m.deductFPErr }
func (m *mockUserRepoGacha) DeductGachaCoins(_, trial, premium uint32) error {
	m.gachaCoinDebits = append(m.gachaCoinDebits, [2]uint32{trial, premium})
	return m.deductGachaCoinsErr
}
func (m *mockUserRepoGacha) AddFrontierPointsFromGacha(_ uint32, _ uint32, _ uint8) error {
	return m.addFPFromGachaErr
}
func (m *mockUserRepoGacha) AdjustFrontierPointsDeduct(_ uint32, _ int) (uint32, error) {
	return m.fpDeductBalance, m.fpDeductErr
}
func (m *mockUserRepoGacha) AdjustFrontierPointsCredit(_ uint32, _ int) (uint32, error) {
	return m.fpCreditBalance, m.fpCreditErr
}
func (m *mockUserRepoGacha) SetLastCharacter(_ uint32, _ uint32) error { return m.setLastCharErr }
func (m *mockUserRepoGacha) GetRights(_ uint32) (uint32, error)        { return m.rights, m.rightsErr }

// --- mockTowerRepo ---

type mockTowerRepo struct {
	settlementErr    error
	settlements      map[string]TowerSettlement
	settlementGains  map[string]int32
	settlementWrites int
	guardianBlock1   uint32
	guardianBlock2   uint32
	scoutBlock1      uint32
	scoutBlock2      uint32
	rewardState      TowerRewardState
	claimedRewards   []uint64
	towerData        TowerData
	towerDataErr     error
	skills           string
	skillsErr        error
	gems             string
	gemsErr          error
	updatedGems      string
	floorBlock       uint8
	floorValue       int32
	floorErr         error
	addedTRP         int32
	addTRPErr        error

	progress      TenrouiraiProgressData
	progressErr   error
	scores        []TenrouiraiCharScore
	scoresErr     error
	guildRP       uint32
	guildRPErr    error
	page          int
	donated       int
	pageRPErr     error
	advanceErr    error
	advanceCalled bool
	donateErr     error
	donatedRP     uint16

	updatedSkills string
	skillCost     int32

	roadSkills        string
	roadSkillsErr     error
	updatedRoadSkills string
	addedTSP          int32
	towerResetRefund  int32
	towerReset        bool

	passedChar    uint32
	passedBlock   uint8
	passedFloor   int32
	passedErr     error
	surveyHistory [5]int32
	surveyErr     error
	dailyBin      []byte
	savedBin      []byte
}

func (m *mockTowerRepo) GetGuardianKills(_ int32) (uint32, uint32, error) {
	return m.guardianBlock1, m.guardianBlock2, nil
}
func (m *mockTowerRepo) RecordGuardianKill(_ int32, _ uint8, _ string, _ uint32, _ *uint8) error {
	return nil
}
func (m *mockTowerRepo) RecordTowerRun(_ int32, _ uint32, _ uint8, _ time.Time, _ TowerMissionStats) error {
	return nil
}
func (m *mockTowerRepo) RecordTowerDailyExtras(_ int32, _ uint32, _ time.Time, _ TowerMissionStats) error {
	return nil
}
func (m *mockTowerRepo) GetTowerScoutScores(_ int32) (uint32, uint32, error) {
	return m.scoutBlock1, m.scoutBlock2, nil
}
func (m *mockTowerRepo) GetTowerRewardState(_ int32, _ uint32, _ time.Time) (TowerRewardState, error) {
	return m.rewardState, nil
}
func (m *mockTowerRepo) GetTowerSurveyHistory(_ int32, _ uint32) ([5]int32, error) {
	return m.surveyHistory, m.surveyErr
}
func (m *mockTowerRepo) GetTowerDailyBin(_ uint32) ([]byte, error) { return m.dailyBin, nil }
func (m *mockTowerRepo) SaveTowerDailyBin(_ uint32, data []byte) error {
	m.savedBin = append([]byte(nil), data...)
	m.dailyBin = m.savedBin
	return nil
}
func (m *mockTowerRepo) RecordTowerRewardClaim(_ int32, _ uint32, kind, index int32, _ uint16, _ uint16) (bool, error) {
	key := towerRewardKey(kind, index)
	if m.rewardState.Claimed == nil {
		m.rewardState.Claimed = make(map[uint64]bool)
	}
	if m.rewardState.Claimed[key] {
		return false, nil
	}
	m.claimedRewards = append(m.claimedRewards, key)
	m.rewardState.Claimed[key] = true
	return true, nil
}
func (m *mockTowerRepo) GetTowerData(_ uint32) (TowerData, error) { return m.towerData, m.towerDataErr }
func (m *mockTowerRepo) GetSkills(_ uint32) (string, error)       { return m.skills, m.skillsErr }
func (m *mockTowerRepo) UpdateSkills(_ uint32, skills string, cost int32) error {
	m.updatedSkills = skills
	m.skillCost = cost
	return nil
}
func (m *mockTowerRepo) GetRoadSkills(_ uint32) (string, error) {
	if m.roadSkills == "" && m.roadSkillsErr == nil {
		return EmptyTowerCSV(64), nil
	}
	return m.roadSkills, m.roadSkillsErr
}
func (m *mockTowerRepo) UpdateRoadSkills(_ uint32, skills string) error {
	m.updatedRoadSkills = skills
	m.roadSkills = skills
	return nil
}
func (m *mockTowerRepo) AddTSP(_ uint32, tsp int32) error {
	m.addedTSP += tsp
	return nil
}
func (m *mockTowerRepo) ResetTowerSkills(_ uint32, refund int32) error {
	m.towerReset = true
	m.towerResetRefund = refund
	m.skills = EmptyTowerCSV(64)
	return nil
}
func (m *mockTowerRepo) UpdateProgress(_ uint32, _, _, _, _ int32) error { return nil }
func (m *mockTowerRepo) AddTowerRankPoints(_ uint32, trp, _, _ int32) (int32, error) {
	m.addedTRP += trp
	return m.towerData.TR, m.addTRPErr
}
func (m *mockTowerRepo) UpdateBlockFloors(_ uint32, block uint8, floors int32) error {
	m.floorBlock = block
	m.floorValue = floors
	return m.floorErr
}
func (m *mockTowerRepo) PassTowerMilestone(charID uint32, block uint8, floor int32) error {
	if m.passedErr != nil {
		return m.passedErr
	}
	m.passedChar, m.passedBlock, m.passedFloor = charID, block, floor
	if block == 1 && m.towerData.Guardian1 < floor {
		m.towerData.Guardian1 = floor
	} else if block == 2 && m.towerData.Guardian2 < floor {
		m.towerData.Guardian2 = floor
	}
	return nil
}
func (m *mockTowerRepo) GetGems(_ uint32) (string, error) { return m.gems, m.gemsErr }
func (m *mockTowerRepo) UpdateGems(_ uint32, gems string) error {
	m.updatedGems = gems
	return nil
}
func (m *mockTowerRepo) GetGemHistory(_ uint32) ([]GemHistory, error) { return nil, nil }
func (m *mockTowerRepo) TransferGem(_, _ uint32, _, _ uint16) error   { return nil }
func (m *mockTowerRepo) GetTenrouiraiProgress(_ uint32) (TenrouiraiProgressData, error) {
	return m.progress, m.progressErr
}
func (m *mockTowerRepo) SubmitTenrouiraiProgress(_, _ uint32, _ TowerMissionStats) error {
	return nil
}
func (m *mockTowerRepo) GetTenrouiraiMissionScores(_ uint32, _ uint8) ([]TenrouiraiCharScore, error) {
	return m.scores, m.scoresErr
}
func (m *mockTowerRepo) GetGuildTowerRP(_ uint32) (uint32, error) { return m.guildRP, m.guildRPErr }
func (m *mockTowerRepo) GetGuildTowerPageAndRP(_ uint32) (int, int, error) {
	return m.page, m.donated, m.pageRPErr
}
func (m *mockTowerRepo) AdvanceTenrouiraiPage(_ uint32) error {
	m.advanceCalled = true
	return m.advanceErr
}
func (m *mockTowerRepo) DonateGuildTowerRP(_ uint32, rp uint16) error {
	m.donatedRP = rp
	return m.donateErr
}

// --- mockCaravanRepo ---

type mockCaravanRepo struct {
	points        CaravanPoints
	pointsErr     error
	addedPoints   int32
	addPointsErr  error
	personalRank  []CaravanRankEntry
	personalErr   error
	guildPoints   int32
	guildPtsErr   error
	addedGuildPts int32
	addGuildErr   error
	guildRank     []CaravanGuildRankEntry
	guildRankErr  error
}

func (m *mockCaravanRepo) GetPoints(_ uint32) (CaravanPoints, error) { return m.points, m.pointsErr }
func (m *mockCaravanRepo) AddPoints(_ uint32, delta int32) error {
	m.addedPoints = delta
	return m.addPointsErr
}
func (m *mockCaravanRepo) GetPersonalRanking() ([]CaravanRankEntry, error) {
	return m.personalRank, m.personalErr
}
func (m *mockCaravanRepo) GetGuildPoints(_ uint32) (int32, error) {
	return m.guildPoints, m.guildPtsErr
}
func (m *mockCaravanRepo) AddGuildPoints(_ uint32, delta int32) error {
	m.addedGuildPts = delta
	return m.addGuildErr
}
func (m *mockCaravanRepo) GetGuildRanking() ([]CaravanGuildRankEntry, error) {
	return m.guildRank, m.guildRankErr
}

// --- mockFestaRepo ---

type mockFestaRepo struct {
	events     []FestaEvent
	eventsErr  error
	teamSouls  uint32
	teamErr    error
	trials     []FestaTrial
	trialsErr  error
	topGuild   FestaGuildRanking
	topErr     error
	topWindow  FestaGuildRanking
	topWinErr  error
	charSouls  uint32
	charErr    error
	hasClaimed bool
	prizes     []Prize
	prizesErr  error

	cleanupErr     error
	cleanupCalled  bool
	insertErr      error
	insertedStart  uint32
	submitErr      error
	submittedSouls []uint16
}

func (m *mockFestaRepo) CleanupAll() error {
	m.cleanupCalled = true
	return m.cleanupErr
}
func (m *mockFestaRepo) InsertEvent(start uint32) error {
	m.insertedStart = start
	return m.insertErr
}
func (m *mockFestaRepo) GetFestaEvents() ([]FestaEvent, error) { return m.events, m.eventsErr }
func (m *mockFestaRepo) GetTeamSouls(_ string) (uint32, error) { return m.teamSouls, m.teamErr }
func (m *mockFestaRepo) GetTrialsWithMonopoly(_ bool) ([]FestaTrial, error) {
	return m.trials, m.trialsErr
}
func (m *mockFestaRepo) GetTopGuildForTrial(_ uint16) (FestaGuildRanking, error) {
	return m.topGuild, m.topErr
}
func (m *mockFestaRepo) GetTopGuildInWindow(_, _ uint32) (FestaGuildRanking, error) {
	return m.topWindow, m.topWinErr
}
func (m *mockFestaRepo) GetCharSouls(_ uint32) (uint32, error)  { return m.charSouls, m.charErr }
func (m *mockFestaRepo) HasClaimedMainPrize(_ uint32) bool      { return m.hasClaimed }
func (m *mockFestaRepo) VoteTrial(_ uint32, _ uint32) error     { return nil }
func (m *mockFestaRepo) RegisterGuild(_ uint32, _ string) error { return nil }
func (m *mockFestaRepo) SubmitSouls(_, _ uint32, souls []uint16) error {
	m.submittedSouls = souls
	return m.submitErr
}
func (m *mockFestaRepo) ClaimPrize(_ uint32, _ uint32) error { return nil }
func (m *mockFestaRepo) ClaimGoalPrize(prizeID, charID uint32, _ string) error {
	return m.ClaimPrize(prizeID, charID)
}
func (m *mockFestaRepo) ListPrizes(_ uint32, _ string) ([]Prize, error) {
	return m.prizes, m.prizesErr
}

// --- mockRengokuRepo ---

type mockRengokuRepo struct {
	ranking    []RengokuScore
	rankingErr error
}

func (m *mockRengokuRepo) UpsertScore(_ uint32, _, _, _, _ uint32) error { return nil }
func (m *mockRengokuRepo) GetRanking(_ uint32, _ uint32) ([]RengokuScore, error) {
	return m.ranking, m.rankingErr
}

// --- mockDivaRepo ---

type mockDivaRepo struct {
	events    []DivaEvent
	eventsErr error

	// Point tracking for tests
	points     map[[2]uint32][2]int64 // [charID, eventID] -> [questPoints, bonusPoints]
	addErr     error
	getErr     error
	totalErr   error
	bead       int
	beads      []int
	beadsErr   error
	beadExpiry time.Time
	beadChoice divaChoice
	days       []DivaDay
	ranks      []DivaRank
}

func (m *mockDivaRepo) DeleteEvents() error             { return nil }
func (m *mockDivaRepo) InsertEvent(_ uint32) error      { return nil }
func (m *mockDivaRepo) GetEvents() ([]DivaEvent, error) { return m.events, m.eventsErr }
func (m *mockDivaRepo) EnsureDivaSongEvent(now time.Time) (DivaEvent, error) {
	if m.eventsErr != nil {
		return DivaEvent{}, m.eventsErr
	}
	if len(m.events) == 0 {
		m.events = []DivaEvent{{ID: 1, StartTime: uint32(now.Unix())}}
	}
	return m.events[len(m.events)-1], nil
}

func (m *mockDivaRepo) AddPoints(charID, eventID, questPoints, bonusPoints uint32) error {
	if m.addErr != nil {
		return m.addErr
	}
	if m.points == nil {
		m.points = make(map[[2]uint32][2]int64)
	}
	key := [2]uint32{charID, eventID}
	cur := m.points[key]
	cur[0] += int64(questPoints)
	cur[1] += int64(bonusPoints)
	m.points[key] = cur
	return nil
}

func (m *mockDivaRepo) GetPoints(charID, eventID uint32) (int64, int64, error) {
	if m.getErr != nil {
		return 0, 0, m.getErr
	}
	if m.points == nil {
		return 0, 0, nil
	}
	p := m.points[[2]uint32{charID, eventID}]
	return p[0], p[1], nil
}

func (m *mockDivaRepo) GetTotalPoints(eventID uint32) (int64, int64, error) {
	if m.totalErr != nil {
		return 0, 0, m.totalErr
	}
	var tq, tb int64
	for k, v := range m.points {
		if k[1] == eventID {
			tq += v[0]
			tb += v[1]
		}
	}
	return tq, tb, nil
}

func (m *mockDivaRepo) GetBeads() ([]int, error) { return m.beads, m.beadsErr }
func (m *mockDivaRepo) AssignBead(_, _ uint32, bead int, now time.Time) error {
	expiry := divaNoon(now).Add(24 * time.Hour)
	if !m.beadExpiry.Equal(expiry) {
		m.beadChoice = divaChoice{First: m.bead}
	}
	if err := m.beadChoice.selectColor(bead); err != nil {
		return err
	}
	m.bead, m.beadExpiry = bead, expiry
	return nil
}
func (m *mockDivaRepo) RecordDivaPoints(charID, eventID, questPoints, bonusPoints uint32, _ time.Time) error {
	return m.AddPoints(charID, eventID, questPoints, bonusPoints)
}
func (m *mockDivaRepo) GetDivaDays(_, _ uint32, _ time.Time) ([]DivaDay, error) {
	return m.days, m.getErr
}
func (m *mockDivaRepo) GetDivaRanking(_, _ uint32, _ time.Time) ([]DivaRank, error) {
	return m.ranks, m.getErr
}
func (m *mockDivaRepo) GetDivaWinningColors(_ uint32, _, _ time.Time) ([]byte, error) {
	return make([]byte, 8), m.getErr
}
func (m *mockDivaRepo) AddBeadPoints(_ uint32, _ int, _ int) error { return nil }
func (m *mockDivaRepo) GetCharacterBeadPoints(_ uint32) (map[int]int, error) {
	return map[int]int{}, nil
}
func (m *mockDivaRepo) GetTotalBeadPoints() (int64, error)      { return 0, nil }
func (m *mockDivaRepo) GetTopBeadPerDay(_ int) (int, error)     { return 0, nil }
func (m *mockDivaRepo) CleanupBeads() error                     { return nil }
func (m *mockDivaRepo) GetPersonalPrizes() ([]DivaPrize, error) { return nil, nil }
func (m *mockDivaRepo) GetGuildPrizes() ([]DivaPrize, error)    { return nil, nil }

func (m *mockDivaRepo) GetDivaMelodyPrizes(time.Time, int) ([]DivaPrize, error) {
	return divaMelodyDisplay(true), nil
}

func (m *mockDivaRepo) GetCharacterInterceptionPoints(_ uint32) (map[string]int, error) {
	return map[string]int{}, nil
}
func (m *mockDivaRepo) AddInterceptionPoints(_ uint32, _ int, _ int) error { return nil }

// --- mockEventRepo ---

type mockEventRepo struct {
	feature       activeFeature
	featureErr    error
	loginBoosts   []loginBoost
	loginBoostErr error
	eventQuests   []EventQuest
	eventQuestErr error
}

func (m *mockEventRepo) GetFeatureWeapon(_ time.Time) (activeFeature, error) {
	return m.feature, m.featureErr
}
func (m *mockEventRepo) InsertFeatureWeapon(_ time.Time, _ uint32) error { return nil }
func (m *mockEventRepo) GetLoginBoosts(_ uint32) ([]loginBoost, error) {
	return m.loginBoosts, m.loginBoostErr
}
func (m *mockEventRepo) InsertLoginBoost(_ uint32, _ uint8, _, _ time.Time) error { return nil }
func (m *mockEventRepo) UpdateLoginBoost(_ uint32, _ uint8, _, _ time.Time) error { return nil }
func (m *mockEventRepo) GetEventQuests() ([]EventQuest, error) {
	return m.eventQuests, m.eventQuestErr
}
func (m *mockEventRepo) GetEventQuestKinds(_ context.Context, questID int) ([]EventQuest, error) {
	var result []EventQuest
	for _, eq := range m.eventQuests {
		if eq.QuestID == questID {
			result = append(result, eq)
		}
	}
	return result, m.eventQuestErr
}
func (m *mockEventRepo) UpdateEventQuestStartTimes(_ []EventQuestUpdate) error { return nil }

// --- mockMiscRepo ---

type mockMiscRepo struct {
	trendWeapons    []uint16
	trendWeaponsErr error
}

func (m *mockMiscRepo) GetTrendWeapons(_ uint8) ([]uint16, error) {
	return m.trendWeapons, m.trendWeaponsErr
}
func (m *mockMiscRepo) UpsertTrendWeapon(_ uint16, _ uint8) error { return nil }

// --- mockMercenaryRepo ---

type mockMercenaryRepo struct {
	nextRastaID   uint32
	rastaIDErr    error
	nextAirouID   uint32
	airouIDErr    error
	loans         []MercenaryLoan
	loansErr      error
	catUsages     []GuildHuntCatUsage
	catUsagesErr  error
	guildAirou    [][]byte
	guildAirouErr error
}

func (m *mockMercenaryRepo) RegisterRasta(uint32) (uint32, error) { return m.nextRastaID, m.rastaIDErr }
func (m *mockMercenaryRepo) NextAirouID() (uint32, error)         { return m.nextAirouID, m.airouIDErr }
func (m *mockMercenaryRepo) GetMercenaryPact(uint32) (MercenaryLoan, bool, error) {
	return MercenaryLoan{}, false, nil
}
func (m *mockMercenaryRepo) ChangeMercenaryPact(uint32, uint32, uint32, uint32, uint8, time.Time) error {
	return nil
}
func (m *mockMercenaryRepo) GetMercenaryContractLogs(uint32) ([]MercenaryContractLog, error) {
	return nil, nil
}
func (m *mockMercenaryRepo) RecordMercenaryHunts(uint32, uint32, time.Time, time.Time, []int32) error {
	return nil
}
func (m *mockMercenaryRepo) PreviewMercenaryHunts(uint32, time.Time) ([]MercenaryHunt, error) {
	return nil, nil
}
func (m *mockMercenaryRepo) ClaimMercenaryHunts(uint32, time.Time) error { return nil }
func (m *mockMercenaryRepo) GetMercenaryLoans(_ uint32) ([]MercenaryLoan, error) {
	return m.loans, m.loansErr
}
func (m *mockMercenaryRepo) GetGuildHuntCatsUsed(_ uint32) ([]GuildHuntCatUsage, error) {
	return m.catUsages, m.catUsagesErr
}
func (m *mockMercenaryRepo) GetGuildAirou(_ uint32) ([][]byte, error) {
	return m.guildAirou, m.guildAirouErr
}

// --- mockCafeRepo ---

type mockCafeRepo struct {
	bonuses       []CafeBonus
	bonusesErr    error
	claimable     []CafeBonus
	claimableErr  error
	bonusItemType uint32
	bonusItemQty  uint32
	bonusItemErr  error
	claims        map[uint32]CafeBonusClaim // ClaimBonus result by bonus ID
	claimErr      error
	claimed       []uint32
}

func (m *mockCafeRepo) ClaimBonus(_, bonusID uint32, _ int64, _ int) (CafeBonusClaim, error) {
	if m.claimErr != nil {
		return CafeBonusClaim{}, m.claimErr
	}
	claim := m.claims[bonusID]
	if claim.Claimed {
		m.claimed = append(m.claimed, bonusID)
	}
	return claim, nil
}

func (m *mockCafeRepo) ResetAccepted(_ uint32) error             { return nil }
func (m *mockCafeRepo) GetBonuses(_ uint32) ([]CafeBonus, error) { return m.bonuses, m.bonusesErr }
func (m *mockCafeRepo) GetClaimable(_ uint32, _ int64) ([]CafeBonus, error) {
	return m.claimable, m.claimableErr
}
func (m *mockCafeRepo) GetBonusItem(_ uint32) (uint32, uint32, error) {
	return m.bonusItemType, m.bonusItemQty, m.bonusItemErr
}
func (m *mockCafeRepo) AcceptBonus(_, _ uint32) error { return nil }

// --- mockTournamentRepo ---

type mockTournamentRepo struct {
	active      *Tournament
	activeErr   error
	cups        []TournamentCup
	subEvents   []TournamentSubEvent
	ranks       []TournamentRankEntry
	registerID  uint32
	registerErr error
	entry       *TournamentEntry
	entryErr    error
}

func (m *mockTournamentRepo) GetActive(_ int64) (*Tournament, error) {
	return m.active, m.activeErr
}
func (m *mockTournamentRepo) GetCups(_ uint32) ([]TournamentCup, error) { return m.cups, nil }
func (m *mockTournamentRepo) GetSubEvents() ([]TournamentSubEvent, error) {
	return m.subEvents, nil
}
func (m *mockTournamentRepo) Register(_, _ uint32) (uint32, error) {
	return m.registerID, m.registerErr
}
func (m *mockTournamentRepo) GetEntry(_, _ uint32) (*TournamentEntry, error) {
	return m.entry, m.entryErr
}
func (m *mockTournamentRepo) SubmitResult(_, _, _, _, _ uint32) error { return nil }
func (m *mockTournamentRepo) GetLeaderboard(_ uint32) ([]TournamentRankEntry, error) {
	return m.ranks, nil
}

func (m *mockTowerRepo) SettleTowerRun(_ uint32, runID string, _ int32, _ time.Time, v TowerSettlement) (int32, error) {
	if m.settlementErr != nil {
		return 0, m.settlementErr
	}
	if m.settlements == nil {
		m.settlements = make(map[string]TowerSettlement)
		m.settlementGains = make(map[string]int32)
	}
	if old, ok := m.settlements[runID]; ok {
		if old != v {
			return 0, fmt.Errorf("different retry")
		}
		return m.settlementGains[runID], nil
	}
	if m.floorErr != nil {
		return 0, m.floorErr
	}
	gain := int32(0)
	if v.Block == 1 {
		gain = towerFloorGain(m.towerData.Block1, v.Floors)
		m.towerData.Block1 += gain
		m.floorValue = m.towerData.Block1
	}
	if v.Block == 2 {
		gain = towerFloorGain(m.towerData.Block2, v.Floors)
		m.towerData.Block2 += gain
		m.floorValue = m.towerData.Block2
	}
	if gain > 0 {
		m.floorBlock = v.Block
	} else {
		m.floorValue = 0
	}
	if v.TR > m.towerData.TR {
		m.towerData.TR = v.TR
	}
	m.towerData.TRP += v.TRP
	m.towerData.TSP += v.TSP
	m.settlements[runID] = v
	m.settlementGains[runID] = gain
	m.settlementWrites++
	return gain, nil
}

func (m *mockTowerRepo) DepositTowerGem(_ uint32, _ string, _ int32, _ int32, _ int32) error {
	return m.gemsErr
}

func (m *mockTowerRepo) GetGemNotice(_ uint32) (int64, int64, error) { return 0, 0, m.gemsErr }
func (m *mockTowerRepo) ReadGemNotice(_ uint32, _ int64) error       { return m.gemsErr }
