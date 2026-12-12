package channelserver

import (
	"context"
	"time"

	"erupe-ce/common/mhfpallone"
	"erupe-ce/common/questlicense"
	"erupe-ce/common/questsupplies"
)

// LegacyCampaignStore serializes legacy authentication, collection and quest
// completion with account-scoped starter receipts.
type LegacyCampaignStore interface {
	Apply(context.Context, uint32, uint32, uint32, string) error
	Acquire(context.Context, uint32, uint32, []uint32) error
	CompleteQuest(context.Context, uint32, uint32, uint32) error
}

// CampaignCatalogStore loads the complete Event House response graph from a
// consistent read-only database snapshot.
type CampaignCatalogStore interface {
	Load(context.Context) (CampaignCatalogSnapshot, error)
}

// QuestSupplyReservationStore records financial obligations only. It provides
// no item offer, native receipt, inventory save or completed-delivery authority.
type QuestSupplyReservationStore interface {
	Reserve(context.Context, questsupplies.Prepared) (QuestSupplyReservationResult, error)
	Replay(context.Context, uint32, uint32, questsupplies.PaidReplayContract) (QuestSupplyReservationResult, bool, error)
	Pending(context.Context, uint32, uint32) ([]QuestSupplyReservation, error)
}

// QuestLicenseStarterEpochStore couples an inventory snapshot to its durable
// starter generation. It is required only by the opt-in license runtime.
type QuestLicenseStarterEpochStore interface {
	LoadSaveDataWithStarterEpoch(context.Context, uint32, uint32) (QuestLicenseStarterEpochSnapshot, error)
	LoadBackupsWithStarterEpoch(context.Context, uint32, uint32, int64) ([]SavedataBackup, error)
	SaveCharacterDataAtomicWithStarterEpoch(SaveAtomicParams, QuestLicenseStarterEpochBaseline) (int64, error)
}

// QuestLicenseStore keeps permanent account rights separate from character
// progression. Replay recovers only an already committed server quote receipt.
type QuestLicenseStore interface {
	BindDefinitions(context.Context, []questlicense.Definition) error
	BindStarterPolicies(context.Context, []QuestLicenseStarterPolicy) error
	Purchase(context.Context, QuestLicensePurchaseRequest, QuestLicenseSale) (QuestLicensePurchaseResult, error)
	Owned(context.Context, uint32, []string) ([]string, error)
	Replay(context.Context, uint32, uint32, uint32, string) (QuestLicensePurchaseResult, bool, error)
}

// QuestLicenseStarterStore queues a free, character-specific starting material.
// It never debits currency or replaces a quest's original completion rewards.
type QuestLicenseStarterStore interface {
	PrepareSave(context.Context, uint32, uint32, []uint32) ([]CampaignReward, error)
	Ensure(context.Context, uint32, uint32, QuestLicenseStarterPolicy) (QuestLicenseStarterResult, error)
	Pending(context.Context, uint32, uint32, string) ([]CampaignReward, error)
	Acquire(context.Context, uint32, uint32, []uint32) error
}

type QuestLicenseRuntimeStore interface {
	Load(context.Context) (QuestLicenseRuntimeSnapshot, error)
}

// Preview ownership is advisory. The purchase transaction rechecks coverage.
type QuestLicensePreviewStore interface {
	PreviewOwnership(context.Context, uint32, uint32, []string) (QuestLicenseOwnership, bool, error)
}

type QuestAccessStore interface {
	Load(context.Context, QuestAccessLoadRequest) (*QuestAccessSnapshot, error)
}

// PalloneRepo is an event-scoped festival ledger, independent of savedata CP
// and the Ryoudama caravan table. Result authorization is server-issued state.
type PalloneRepo interface {
	RegisterPalloneEvent(PalloneEvent, []PalloneRoute) error
	GetPalloneEvent(int32) (*PalloneEvent, error)
	GetPalloneRoutes(int32) ([]PalloneRoute, error)
	SettlePalloneResult(PalloneRunReceipt, PalloneSubmission, time.Time) (PalloneSettlement, error)
	GetPalloneScores(int32, uint32) ([]mhfpallone.Score, error)
	GetPallonePersonalRanking(int32, *int32, uint32, int) ([]mhfpallone.PersonalRanking, error)
	GetPalloneGuildRanking(int32, *int32) ([]mhfpallone.GuildRanking, error)
	GetPalloneRanks(int32, uint32, uint32) ([]mhfpallone.RankScore, error)
}

// Native authorization and payout are optional capabilities of the festival
// store; a read-only integration must not manufacture either kind of receipt.
type PalloneRunRepository interface {
	SavePalloneRunReport(PalloneRunReceipt, *PalloneSubmission, bool, time.Time) (*PalloneReadyRun, error)
	ReadyPalloneRuns(time.Time) ([]PalloneReadyRun, error)
	RejectPalloneRunReport(uint32, string, string, time.Time) error
}
type PalloneRewardRepository interface {
	OfferPalloneRewards(int32, uint32, bool, []uint32, time.Time) ([]PalloneRewardOffer, error)
	PreparePalloneRewardClaims(uint32, []uint32, time.Time) ([]PalloneRewardOffer, error)
	FinalizePalloneEvent(int32, time.Time) (bool, error)
	PalloneRewardCatalog(int32) (PalloneRewardCatalog, error)
	PendingPalloneRP(uint32) ([]PalloneRPAward, error)
	FinalizeEndedPalloneEvents(time.Time) error
}
type PalloneGPRewardSaver interface {
	UpdateGCPAndPactWithClientRewards(uint32, uint32, uint32, []uint32, []uint32) error
}

// Repository interfaces decouple handlers from concrete PostgreSQL implementations,
// enabling mock/stub injection for unit tests and alternative storage backends.

// CharacterRepo defines the contract for character data access.
type CharacterRepo interface {
	LoadColumn(charID uint32, column string) ([]byte, error)
	SaveColumn(charID uint32, column string, data []byte) error
	ReadInt(charID uint32, column string) (int, error)
	AdjustInt(charID uint32, column string, delta int) (int, error)
	SpendInt(charID uint32, column string, amount int) (int, error)
	GetName(charID uint32) (string, error)
	ListFriends(charID uint32) ([]FriendListEntry, error)
	GetUserID(charID uint32) (uint32, error)
	UpdateLastLogin(charID uint32, timestamp int64) error
	UpdateTimePlayed(charID uint32, timePlayed int) error
	GetCharIDsByUserID(userID uint32) ([]uint32, error)
	ReadTime(charID uint32, column string, defaultVal time.Time) (time.Time, error)
	SaveTime(charID uint32, column string, value time.Time) error
	SaveInt(charID uint32, column string, value int) error
	SaveBool(charID uint32, column string, value bool) error
	SaveString(charID uint32, column string, value string) error
	ReadBool(charID uint32, column string) (bool, error)
	ReadString(charID uint32, column string) (string, error)
	LoadColumnWithDefault(charID uint32, column string, defaultVal []byte) ([]byte, error)
	SetDeleted(charID uint32) error
	UpdateDailyCafe(charID uint32, dailyTime time.Time, bonusQuests, dailyQuests uint32) error
	ResetDailyQuests(charID uint32) error
	ReadEtcPoints(charID uint32) (bonusQuests, dailyQuests, promoPoints uint32, err error)
	ClaimDailyCafe(charID uint32, claimUntil time.Time, bonusQuests, dailyQuests uint32, maximumNP int) (bool, error)
	ReadDailyEtcPoints(charID uint32, now time.Time) (bonusQuests, dailyQuests, promoPoints uint32, err error)
	AdjustEtcPoint(charID uint32, pointType uint8, delta int16) error
	AddCappedNetcafePoints(charID uint32, delta int, maximumNP int) error
	ResetCafeTime(charID uint32, cafeReset time.Time) error
	UpdateGuildPostChecked(charID uint32) error
	ReadGuildPostChecked(charID uint32) (time.Time, error)
	SaveMercenary(charID uint32, data []byte, rastaID uint32) error
	UpdateGCPAndPact(charID uint32, gcp uint32, pactID uint32) error
	UpdateGCPAndPactWithDivaRewards(charID uint32, gcp uint32, pactID uint32, ids []uint32) error
	FindByRastaID(rastaID int) (charID uint32, name string, err error)
	SaveCharacterData(charID uint32, compSave []byte, hr, gr uint16, isFemale bool, weaponType uint8, weaponID uint16) error
	SaveHouseData(charID uint32, houseTier []byte, houseData, bookshelf, gallery, tore, garden []byte) error
	LoadSaveData(charID uint32) (uint32, []byte, bool, string, error)
	SaveBackup(charID uint32, slot int, data []byte) error
	GetLastBackupTime(charID uint32) (time.Time, error)
	// SaveCharacterDataAtomic performs all save-related writes in a single
	// database transaction: character data, house data, checksum, and
	// optionally a backup snapshot. If any step fails, everything is rolled back.
	SaveCharacterDataAtomic(params SaveAtomicParams) error
	// LoadSaveDataWithHash loads savedata along with its stored SHA-256 hash.
	// The hash may be nil for characters saved before checksums were introduced.
	LoadSaveDataWithHash(charID uint32) (id uint32, savedata []byte, isNew bool, name string, hash []byte, err error)
	// LoadBackupsByRecency returns all backup slots for a character ordered
	// most-recent first. Returns an empty slice if no backups exist.
	LoadBackupsByRecency(charID uint32) ([]SavedataBackup, error)
}

// GuildRepo defines the contract for guild data access.
type GuildRepo interface {
	GetByID(guildID uint32) (*Guild, error)
	GetByCharID(charID uint32) (*Guild, error)
	ListAll() ([]*Guild, error)
	Create(leaderCharID uint32, guildName string) (int32, error)
	Save(guild *Guild) error
	Disband(guildID uint32) error
	RemoveCharacter(guildID, charID uint32) error
	AcceptApplication(guildID, charID uint32) error
	CreateApplication(guildID, charID, actorID uint32, appType GuildApplicationType) error
	CreateInviteWithMail(guildID, charID, actorID uint32, mailSenderID, mailRecipientID uint32, mailSubject, mailBody string) error
	HasInvite(guildID, charID uint32) (bool, error)
	CancelInvite(guildID, inviteID uint32) error
	AcceptInvite(guildID, charID uint32) error
	DeclineInvite(guildID, charID uint32) error
	RejectApplication(guildID, charID uint32) error
	ArrangeCharacters(guildID uint32, charIDs []uint32) error
	GetApplication(guildID, charID uint32, appType GuildApplicationType) (*GuildApplication, error)
	HasApplication(guildID, charID uint32) (bool, error)
	GetItemBox(guildID uint32) ([]byte, error)
	SaveItemBox(guildID uint32, data []byte) error
	// UpdateItemBox applies mutate under a row lock so concurrent members cannot
	// lose each other's writes.
	UpdateItemBox(guildID uint32, mutate func(current []byte) []byte) error
	GetMembers(guildID uint32, applicants bool) ([]*GuildMember, error)
	GetCharacterMembership(charID uint32) (*GuildMember, error)
	SaveMember(member *GuildMember) error
	SetAvoidLeadership(guildID, charID uint32, avoid bool) error
	ResignLeadership(guildID, actorCharID uint32) (uint32, error)
	SetRecruiting(guildID uint32, recruiting bool) error
	SetPugiOutfits(guildID uint32, outfits uint32) error
	SetRecruiter(guildID, actorCharID, targetCharID uint32, allowed bool) error
	AddMemberDailyRP(charID uint32, amount uint16) error
	ExchangeEventRP(guildID uint32, amount uint16) (uint32, error)
	AddRankRP(guildID uint32, amount uint16) error
	AddEventRP(guildID uint32, amount uint16) error
	GetRoomRP(guildID uint32) (uint16, error)
	SetRoomRP(guildID uint32, rp uint16) error
	AddRoomRP(guildID uint32, amount uint16) error
	SetRoomExpiry(guildID uint32, expiry time.Time) error
	ListPosts(guildID uint32, postType int) ([]*MessageBoardPost, error)
	CreatePost(guildID, authorID, stampID uint32, postType int, title, body string, maxPosts int) error
	DeletePost(guildID, postID uint32) error
	UpdatePost(guildID, postID uint32, title, body string) error
	UpdatePostStamp(guildID, postID, stampID uint32) error
	GetPostLikedBy(guildID, postID uint32) (string, error)
	SetPostLikedBy(guildID, postID uint32, likedBy string) error
	CountNewPosts(guildID uint32, since time.Time) (int, error)
	GetAllianceByID(allianceID uint32) (*GuildAlliance, error)
	ListAlliances() ([]*GuildAlliance, error)
	CreateAlliance(name string, parentGuildID uint32) error
	CreateAllianceForMember(name string, parentGuildID, actorCharID uint32) error
	DeleteAlliance(allianceID uint32) error
	RemoveGuildFromAlliance(allianceID, guildID, subGuild1ID, subGuild2ID uint32) error
	LeaveAlliance(allianceID, guildID, actorCharID uint32) error
	KickGuildFromAlliance(allianceID, guildID, actorCharID uint32) error
	SetAllianceRecruiting(allianceID uint32, recruiting bool) error
	ApplyToAlliance(allianceID, guildID, actorCharID uint32) error
	DecideAllianceApplication(allianceID, parentGuildID, applicantGuildID, actorCharID uint32, accept bool) error
	GetPendingAllianceID(guildID uint32) (uint32, error)
	ListAllianceApplicants(allianceID uint32) ([]Guild, error)
	ListVisibleAdventures(charID uint32, now int64) ([]GuildAdventure, error)
	CreateAdventure(guildID, destination uint32, depart, returnTime int64) error
	CreateAdventureForGuild(guildID, actorCharID, destination uint32, depart, returnTime int64) error
	CreateAdventureWithCharge(guildID, destination, charge uint32, depart, returnTime int64) error
	CreateAdventureWithChargeForGuild(guildID, actorCharID, destination, charge uint32, depart, returnTime int64) error
	CollectAdventure(adventureID uint32, charID uint32) error
	CollectAdventureForGuild(guildID, adventureID, charID uint32) error
	ChargeAdventure(adventureID uint32, amount uint32) error
	ChargeAdventureForGuild(guildID, adventureID, charID, amount uint32) error
	GetPendingHunt(charID uint32) (*TreasureHunt, error)
	ListGuildHunts(guildID, charID uint32) ([]*TreasureHunt, error)
	CreateHunt(guildID, hostID, destination, level uint32, huntData []byte, catsUsed string) error
	CreateHuntForGuild(guildID, hostID, destination, level uint32, huntData []byte, catsUsed string) error
	AcquireHunt(huntID uint32) error
	AcquireHuntForGuild(guildID, huntID, actorCharID uint32) error
	RegisterHuntReport(huntID, charID uint32) error
	RegisterHuntReportForGuild(guildID, huntID, charID uint32) error
	CollectHunt(huntID uint32) error
	CollectHuntForGuild(guildID, huntID, actorCharID uint32) error
	ClaimHuntReward(huntID, charID uint32) error
	ClaimHuntRewardForGuild(guildID, huntID, charID uint32) error
	ListMeals(guildID uint32) ([]*GuildMeal, error)
	CreateMeal(guildID, mealID, level uint32, createdAt time.Time) (uint32, error)
	CreateMealForGuild(guildID, actorCharID, mealID, level uint32, createdAt time.Time) (uint32, error)
	UpdateMeal(mealID, newMealID, level uint32, createdAt time.Time) error
	UpdateMealForGuild(guildID, actorCharID, mealID, newMealID, level uint32, createdAt time.Time) error
	ClaimHuntBox(charID uint32, claimedAt time.Time) error
	ListGuildKills(guildID, charID uint32) ([]*GuildKill, error)
	CountGuildKills(guildID, charID uint32) (int, error)
	ClearTreasureHunt(charID uint32) error
	InsertKillLog(charID uint32, monster int, quantity uint8, timestamp time.Time) error
	ListInvites(guildID uint32) ([]*GuildInvite, error)
	RolloverDailyRP(guildID uint32, noon time.Time) error
	AddWeeklyBonusUsers(guildID uint32, numUsers uint8) error
	AddWeeklyBonusUsersForMember(guildID, actorCharID uint32, numUsers uint8) error
	FindOrCreateReturnGuild(returnType uint8, nameTemplate string) (uint32, error)
	// JoinReturnGuild atomically leaves the former guild (including leadership
	// transfer or empty-guild disband) and joins the automatic guild.
	JoinReturnGuild(charID uint32, returnType uint8, nameTemplate string) (uint32, error)
	AddMember(guildID, charID uint32) error
}

// GuildMissionRepo defines transactional persistence for guild-wide targets.
type GuildMissionRepo interface {
	GetSnapshot(charID uint32, now time.Time) (GuildMissionSnapshot, error)
	Start(charID uint32, def GuildMissionDefinition, now time.Time) (GuildMissionRun, error)
	AddProgress(charID, missionID, requested uint32, now time.Time) (GuildMissionProgressResult, error)
	Cancel(charID, missionID uint32, now time.Time) error
}

// HuntRecordRepo persists the fastest quest time observed for each
// hunter/monster/quest/rank/form identity.
type HuntRecordRepo interface {
	UpsertPersonalBest(record HuntRecordUpsert) error
}

// WeaponUsageRepo records one authenticated hunter's weapon class when that
// hunter first enters a quest stage.
type WeaponUsageRepo interface {
	RecordQuestDeparture(characterID uint32) (weaponType uint8, ok bool, err error)
}

// RavienteRunRepo persists whole-siege team records.  Completion writes the
// final participant snapshot and status in one transaction.
type RavienteRunRepo interface {
	AbortActive(channelKey string, endedAt time.Time, reason string) error
	Start(channelKey string, generation uint16, startedAt time.Time) (int64, error)
	AddParticipant(runID int64, kind RavienteRunKind, participant RavienteRunParticipant) error
	Complete(runID int64, kind RavienteRunKind, endedAt time.Time, duration time.Duration, participants []RavienteRunParticipant) error
	Abort(runID int64, endedAt time.Time, reason string) error
	ResolveQuestKind(questID uint16) (RavienteRunKind, bool, error)
}

// QuestStatsRepo defines the contract for server-wide quest clear/failure counts.
type QuestStatsRepo interface {
	// RecordResult adds one clear or one failure for a quest.
	RecordResult(questID uint16, questName string, cleared bool) error
}

// UserRepo defines the contract for user account data access.
type UserRepo interface {
	GetGachaPoints(userID uint32) (fp, premium, trial uint32, err error)
	GetTrialCoins(userID uint32) (uint16, error)
	DeductTrialCoins(userID uint32, amount uint32) error
	DeductPremiumCoins(userID uint32, amount uint32) error
	DeductGachaCoins(userID, trial, premium uint32) error
	AddPremiumCoins(userID uint32, amount uint32) error
	AddTrialCoins(userID uint32, amount uint32) error
	DeductFrontierPoints(userID uint32, amount uint32) error
	AddFrontierPoints(userID uint32, amount uint32) error
	AdjustFrontierPointsDeduct(userID uint32, amount int) (uint32, error)
	AdjustFrontierPointsCredit(userID uint32, amount int) (uint32, error)
	AddFrontierPointsFromGacha(userID uint32, gachaID uint32, entryType uint8) error
	GetRights(userID uint32) (uint32, error)
	SetRights(userID uint32, rights uint32) error
	IsOp(userID uint32) (bool, error)
	SetLastCharacter(userID uint32, charID uint32) error
	GetTimer(userID uint32) (bool, error)
	SetTimer(userID uint32, value bool) error
	CountByPSNID(psnID string) (int, error)
	SetPSNID(userID uint32, psnID string) error
	GetDiscordToken(userID uint32) (string, error)
	SetDiscordToken(userID uint32, token string) error
	GetItemBox(userID uint32) ([]byte, error)
	SetItemBox(userID uint32, data []byte) error
	// UpdateItemBox applies mutate under a row lock so concurrent sessions on the
	// same account cannot lose each other's writes.
	UpdateItemBox(userID uint32, mutate func(current []byte) []byte) error
	LinkDiscord(discordID string, token string) (string, error)
	SetPasswordByDiscordID(discordID string, hash []byte) error
	GetByIDAndUsername(charID uint32) (userID uint32, username string, err error)
	BanUser(userID uint32, expires *time.Time) error
	// GetLanguage returns the user's preferred language code (e.g. "en", "jp").
	// An empty string means the user has no preference set and the server
	// default should be used.
	GetLanguage(userID uint32) (string, error)
	// SetLanguage stores the user's preferred language code. Passing an empty
	// string clears the preference (reverts to server default on next login).
	SetLanguage(userID uint32, lang string) error
}

// GachaRepo defines the contract for gacha system data access.
type GachaRepo interface {
	RecordPlay(gachaID uint32, drawCount int) error
	GetEntryForTransaction(gachaID uint32, rollID uint8) (itemType uint8, itemNumber uint16, rolls int, err error)
	GetRewardPool(gachaID uint32) ([]GachaEntry, error)
	GetItemsForEntry(entryID uint32) ([]GachaItem, error)
	GetGuaranteedItems(rollType uint8, gachaID uint32) ([]GachaItem, error)
	GetStepupStep(gachaID uint32, charID uint32) (uint8, error)
	GetStepupWithTime(gachaID uint32, charID uint32) (uint8, time.Time, error)
	HasEntryType(gachaID uint32, entryType uint8) (bool, error)
	DeleteStepup(gachaID uint32, charID uint32) error
	InsertStepup(gachaID uint32, step uint8, charID uint32) error
	GetBoxEntryIDs(gachaID uint32, charID uint32) ([]uint32, error)
	GetBoxDrawCounts(gachaID uint32, charID uint32) ([]BoxDrawCount, error)
	IsOneTimeBox(gachaID uint32) (bool, error)
	InsertBoxEntry(gachaID uint32, entryID uint32, charID uint32) error
	DeleteBoxEntries(gachaID uint32, charID uint32) error
	ListShop() ([]Gacha, error)
	GetShopType(shopID uint32) (int, error)
	GetAllEntries(gachaID uint32) ([]GachaEntry, error)
	GetWeightDivisor(gachaID uint32) (float64, error)
}

// HouseRepo defines the contract for house/housing data access.
type HouseRepo interface {
	UpdateInterior(charID uint32, data []byte) error
	GetHouseByCharID(charID uint32) (HouseData, error)
	SearchHousesByName(name string) ([]HouseData, error)
	UpdateHouseState(charID uint32, state uint8, password string) error
	GetHouseAccess(charID uint32) (state uint8, password string, err error)
	GetHouseContents(charID uint32) (houseTier, houseData, houseFurniture, bookshelf, gallery, tore, garden []byte, err error)
	GetMission(charID uint32) ([]byte, error)
	UpdateMission(charID uint32, data []byte) error
	InitializeWarehouse(charID uint32) error
	GetWarehouseNames(charID uint32) (itemNames, equipNames [10]string, err error)
	RenameWarehouseBox(charID uint32, boxType uint8, boxIndex uint8, name string) error
	GetWarehouseItemData(charID uint32, index uint8) ([]byte, error)
	UpdateWarehouseItemData(charID uint32, index uint8, update func([]byte) ([]byte, error)) error
	GetWarehouseEquipData(charID uint32, index uint8) ([]byte, error)
	SetWarehouseEquipData(charID uint32, index uint8, data []byte) error
	GetTitles(charID uint32) ([]Title, error)
	AcquireTitle(titleID uint16, charID uint32) error
}

// FestaRepo defines the contract for festa event data access.
type FestaRepo interface {
	CleanupAll() error
	InsertEvent(startTime uint32) error
	GetFestaEvents() ([]FestaEvent, error)
	GetTeamSouls(team string) (uint32, error)
	GetTrialsWithMonopoly(monopoly bool) ([]FestaTrial, error)
	GetTopGuildForTrial(trialType uint16) (FestaGuildRanking, error)
	GetTopGuildInWindow(start, end uint32) (FestaGuildRanking, error)
	GetCharSouls(charID uint32) (uint32, error)
	HasClaimedMainPrize(charID uint32) bool
	VoteTrial(charID uint32, trialID uint32) error
	RegisterGuild(guildID uint32, team string) error
	SubmitSouls(charID, guildID uint32, souls []uint16) error
	ClaimPrize(prizeID uint32, charID uint32) error
	ClaimGoalPrize(prizeID, charID uint32, prizeType string) error
	ListPrizes(charID uint32, prizeType string) ([]Prize, error)
}

// TowerRepo defines the contract for tower/tenrouirai data access.
type TowerRepo interface {
	DepositTowerGem(charID uint32, runID string, slot int32, gem, quantity int32) error
	SettleTowerRun(charID uint32, runID string, earthID int32, dayStart time.Time, receipt TowerSettlement) (int32, error)
	GetGuardianKills(earthID int32) (uint32, uint32, error)
	RecordGuardianKill(earthID int32, block uint8, runID string, charID uint32, weaponType *uint8) error
	RecordTowerRun(earthID int32, charID uint32, block uint8, dayStart time.Time, stats TowerMissionStats) error
	RecordTowerDailyExtras(earthID int32, charID uint32, dayStart time.Time, stats TowerMissionStats) error
	GetTowerScoutScores(earthID int32) (uint32, uint32, error)
	GetTowerRewardState(earthID int32, charID uint32, dayStart time.Time) (TowerRewardState, error)
	GetTowerSurveyHistory(earthID int32, charID uint32) ([5]int32, error)
	GetTowerDailyBin(charID uint32) ([]byte, error)
	SaveTowerDailyBin(charID uint32, data []byte) error
	RecordTowerRewardClaim(earthID int32, charID uint32, kind, index int32, itemID uint16, quantity uint16) (bool, error)
	GetTowerData(charID uint32) (TowerData, error)
	GetSkills(charID uint32) (string, error)
	UpdateSkills(charID uint32, skills string, cost int32) error
	GetRoadSkills(charID uint32) (string, error)
	UpdateRoadSkills(charID uint32, skills string) error
	AddTSP(charID uint32, tsp int32) error
	ResetTowerSkills(charID uint32, refund int32) error
	UpdateProgress(charID uint32, tr, trp, cost, block1 int32) error
	UpdateBlockFloors(charID uint32, block uint8, floors int32) error
	PassTowerMilestone(charID uint32, block uint8, floor int32) error
	AddTowerRankPoints(charID uint32, trp, perRank, tspPerRank int32) (int32, error)
	GetGems(charID uint32) (string, error)
	UpdateGems(charID uint32, gems string) error
	GetGemHistory(charID uint32) ([]GemHistory, error)
	GetGemNotice(charID uint32) (int64, int64, error)
	ReadGemNotice(charID uint32, through int64) error
	TransferGem(senderID, receiverID uint32, gemID uint16, message uint16) error
	GetTenrouiraiProgress(guildID uint32) (TenrouiraiProgressData, error)
	SubmitTenrouiraiProgress(guildID, charID uint32, stats TowerMissionStats) error
	GetTenrouiraiMissionScores(guildID uint32, missionIndex uint8) ([]TenrouiraiCharScore, error)
	GetGuildTowerRP(guildID uint32) (uint32, error)
	GetGuildTowerPageAndRP(guildID uint32) (page int, donated int, err error)
	AdvanceTenrouiraiPage(guildID uint32) error
	DonateGuildTowerRP(guildID uint32, rp uint16) error
}

// RengokuRepo defines the contract for rengoku score/ranking data access.
type RengokuRepo interface {
	UpsertScore(charID uint32, maxStagesMp, maxPointsMp, maxStagesSp, maxPointsSp uint32) error
	GetRanking(leaderboard uint32, guildID uint32) ([]RengokuScore, error)
}

// CaravanRepo defines the contract for caravan/ryoudama points and ranking data access.
type CaravanRepo interface {
	GetPoints(charID uint32) (CaravanPoints, error)
	AddPoints(charID uint32, delta int32) error
	GetPersonalRanking() ([]CaravanRankEntry, error)
	GetGuildPoints(guildID uint32) (int32, error)
	AddGuildPoints(guildID uint32, delta int32) error
	GetGuildRanking() ([]CaravanGuildRankEntry, error)
}

// MailRepo defines the contract for in-game mail data access.
type MailRepo interface {
	SendMail(senderID, recipientID uint32, subject, body string, itemID, itemAmount uint16, isGuildInvite, isSystemMessage bool) error
	GetListForCharacter(charID uint32) ([]Mail, error)
	GetByID(id int) (*Mail, error)
	MarkRead(id int) error
	MarkDeleted(id int) error
	SetLocked(id int, locked bool) error
	MarkItemReceived(id int) error
}

// StampRepo defines the contract for stamp card data access.
type StampRepo interface {
	ClaimDaily(charID uint32, stampType string, periodStart time.Time) (total, redeemed uint16, added bool, err error)
	ExchangeYearly(charID uint32) (total, redeemed uint16, err error)
	Exchange(charID uint32, stampType string) (total, redeemed uint16, err error)
	GetMonthlyClaimed(charID uint32, monthlyType string) (time.Time, error)
	SetMonthlyClaimed(charID uint32, monthlyType string, now time.Time) error
	HasMonthlyCourseGift(userID uint32, courseID uint16, periodStart time.Time) (bool, error)
	ClaimMonthlyCourseGift(userID, charID uint32, courseID, quantity uint16, periodStart time.Time) (bool, error)
}

// DistributionRepo defines the contract for distribution/event item data access.
type DistributionRepo interface {
	List(charID uint32, distType uint8) ([]Distribution, error)
	GetItems(distributionID uint32) ([]DistributionItem, error)
	RecordAccepted(distributionID, charID uint32) error
	GetDescription(distributionID uint32) (string, error)
}

// SessionRepo defines the contract for session/login token data access.
type SessionRepo interface {
	ValidateLoginToken(token string, sessionID uint32, charID uint32) error
	BindSession(token string, serverID uint16, charID uint32) error
	ClearSession(token string) error
	UpdatePlayerCount(serverID uint16, count int) error
}

// EventRepo defines the contract for event/login boost data access.
type EventRepo interface {
	GetFeatureWeapon(startTime time.Time) (activeFeature, error)
	InsertFeatureWeapon(startTime time.Time, features uint32) error
	GetLoginBoosts(charID uint32) ([]loginBoost, error)
	InsertLoginBoost(charID uint32, weekReq uint8, expiration, reset time.Time) error
	UpdateLoginBoost(charID uint32, weekReq uint8, expiration, reset time.Time) error
	GetEventQuests() ([]EventQuest, error)
	GetEventQuestKinds(ctx context.Context, questID int) ([]EventQuest, error)
	UpdateEventQuestStartTimes(updates []EventQuestUpdate) error
}

// AchievementRepo defines the contract for achievement data access.
type AchievementRepo interface {
	EnsureExists(charID uint32) error
	GetAllScores(charID uint32) ([33]int32, error)
	IncrementScore(charID uint32, achievementID uint8) error
	GetDisplayedLevels(charID uint32) ([]byte, error)
	SaveDisplayedLevels(charID uint32, levels []byte) error
}

// ShopRepo defines the contract for shop data access.
type ShopRepo interface {
	GetShopItems(shopType uint8, shopID uint32, charID uint32) ([]ShopItem, error)
	RecordPurchase(charID, shopItemID, quantity uint32) error
	GetFpointItem(tradeID uint32) (quantity, fpoints int, err error)
	GetFpointExchangeList() ([]FPointExchange, error)
}

// CafeRepo defines the contract for cafe bonus data access.
type CafeRepo interface {
	ResetAccepted(charID uint32) error
	GetBonuses(charID uint32) ([]CafeBonus, error)
	GetClaimable(charID uint32, elapsedSec int64) ([]CafeBonus, error)
	GetBonusItem(bonusID uint32) (itemType, quantity uint32, err error)
	AcceptBonus(bonusID, charID uint32) error
	ClaimBonus(charID, bonusID uint32, elapsedSec int64, maxPoints int) (CafeBonusClaim, error)
}

// GoocooRepo defines the contract for goocoo (pet) data access.
type GoocooRepo interface {
	LoadSlots(charID uint32) (GoocooSlots, error)
	// UpdateSlots applies one packet atomically. A nil value clears the
	// specified slot, and omitted slots retain their current value.
	UpdateSlots(charID uint32, changes map[uint32][]byte) error
}

// DivaPrize represents a single reward milestone for the personal or guild track.
type DivaPrize struct {
	ID         int
	Type       string
	PointsReq  int
	ItemType   int
	ItemID     int
	Quantity   int
	GR         bool
	Repeatable bool
}

// DivaRepo defines the contract for diva event data access.
type DivaRepo interface {
	DeleteEvents() error
	InsertEvent(startEpoch uint32) error
	GetEvents() ([]DivaEvent, error)
	EnsureDivaSongEvent(now time.Time) (DivaEvent, error)
	AddPoints(charID uint32, eventID uint32, questPoints, bonusPoints uint32) error
	GetPoints(charID uint32, eventID uint32) (questPoints, bonusPoints int64, err error)
	GetTotalPoints(eventID uint32) (questPoints, bonusPoints int64, err error)

	// Bead management
	GetBeads() ([]int, error)
	AssignBead(characterID, eventID uint32, beadIndex int, now time.Time) error
	RecordDivaPoints(charID, eventID, questPoints, bonusPoints uint32, now time.Time) error
	GetDivaDays(charID, eventID uint32, firstDay time.Time) ([]DivaDay, error)
	GetDivaRanking(eventID, charID uint32, cutoff time.Time) ([]DivaRank, error)
	GetDivaWinningColors(eventID uint32, firstDay, now time.Time) ([]byte, error)
	AddBeadPoints(characterID uint32, beadIndex int, points int) error
	GetCharacterBeadPoints(characterID uint32) (map[int]int, error)
	GetTotalBeadPoints() (int64, error)
	GetTopBeadPerDay(day int) (int, error)
	CleanupBeads() error

	// Prize rewards
	GetPersonalPrizes() ([]DivaPrize, error)
	GetGuildPrizes() ([]DivaPrize, error)

	// Interception points (guild_characters.interception_points JSON)
	GetCharacterInterceptionPoints(characterID uint32) (map[string]int, error)
	AddInterceptionPoints(characterID uint32, questFileID int, points int) error
}

// MiscRepo defines the contract for miscellaneous data access.
type MiscRepo interface {
	GetTrendWeapons(weaponType uint8) ([]uint16, error)
	UpsertTrendWeapon(weaponID uint16, weaponType uint8) error
}

// ScenarioRepo defines the contract for scenario counter data access.
type ScenarioRepo interface {
	GetCounters() ([]Scenario, error)
}

// MercenaryRepo defines the contract for mercenary/rasta data access.
type MercenaryRepo interface {
	RegisterRasta(charID uint32) (uint32, error)
	NextAirouID() (uint32, error)
	GetMercenaryPact(charID uint32) (MercenaryLoan, bool, error)
	GetMercenaryLoans(charID uint32) ([]MercenaryLoan, error)
	ChangeMercenaryPact(owner, borrower, actor, rastaID uint32, op uint8, now time.Time) error
	GetMercenaryContractLogs(charID uint32) ([]MercenaryContractLog, error)
	RecordMercenaryHunts(borrower, rastaID uint32, startedAt, endedAt time.Time, monsters []int32) error
	PreviewMercenaryHunts(owner uint32, now time.Time) ([]MercenaryHunt, error)
	ClaimMercenaryHunts(owner uint32, now time.Time) error
	GetGuildHuntCatsUsed(charID uint32) ([]GuildHuntCatUsage, error)
	GetGuildAirou(guildID uint32) ([][]byte, error)
}

// Tournament represents a tournament schedule entry.
type Tournament struct {
	ID         uint32 `db:"id"`
	Name       string `db:"name"`
	StartTime  int64  `db:"start_time"`
	EntryEnd   int64  `db:"entry_end"`
	RankingEnd int64  `db:"ranking_end"`
	RewardEnd  int64  `db:"reward_end"`
}

// TournamentCup represents a competition category within a tournament.
type TournamentCup struct {
	ID          uint32 `db:"id"`
	CupGroup    int16  `db:"cup_group"`
	CupType     int16  `db:"cup_type"`
	Unk         int16  `db:"unk"`
	Name        string `db:"name"`
	Description string `db:"description"`
}

// TournamentSubEvent represents a specific hunt/fish target within a cup group.
type TournamentSubEvent struct {
	ID           uint32 `db:"id"`
	CupGroup     int16  `db:"cup_group"`
	EventSubType int16  `db:"event_sub_type"`
	QuestFileID  uint32 `db:"quest_file_id"`
	Name         string `db:"name"`
}

// TournamentRankEntry is a single entry in a leaderboard.
type TournamentRankEntry struct {
	CharID    uint32
	Rank      uint32
	Grade     uint16
	HR        uint16
	GR        uint16
	CharName  string
	GuildName string
}

// TournamentEntry represents a player's registration for a tournament.
type TournamentEntry struct {
	ID           uint32 `db:"id"`
	CharID       uint32 `db:"char_id"`
	TournamentID uint32 `db:"tournament_id"`
}

// TournamentRepo defines the contract for tournament schedule and result data access.
type TournamentRepo interface {
	GetActive(now int64) (*Tournament, error)
	GetCups(tournamentID uint32) ([]TournamentCup, error)
	GetSubEvents() ([]TournamentSubEvent, error)
	Register(charID, tournamentID uint32) (entryID uint32, err error)
	GetEntry(charID, tournamentID uint32) (*TournamentEntry, error)
	SubmitResult(charID, tournamentID, eventID, questSlot, stageHandle uint32) error
	GetLeaderboard(eventID uint32) ([]TournamentRankEntry, error)
}
