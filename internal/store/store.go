// Package store is the persistence layer over PocketBase: schema
// migrations plus typed accessors for users, chats, agents, skills,
// tasks, automations and settings.
package store

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"keryx-server/internal/secure"
)

// Sentinel errors returned by the store; callers match them with errors.Is.
var (
	ErrNotFound     = errors.New("not found")
	ErrForbidden    = errors.New("forbidden")
	ErrInvalid      = errors.New("invalid input")
	ErrLimitReached = errors.New("limit reached")
)

// Store is the persistence layer: a PocketBase app plus the encryptor for stored secrets.
type Store struct {
	App       core.App
	Encryptor *secure.Encryptor
}

// New creates a Store over app using encryptor for secret fields.
func New(app core.App, encryptor *secure.Encryptor) *Store {
	return &Store{App: app, Encryptor: encryptor}
}

// EnsureSchema creates or migrates every collection and seeds the model catalog. It is idempotent and safe to run on every boot.
func (s *Store) EnsureSchema() error {
	users, err := s.ensureCoreCollections()
	if err != nil {
		return err
	}
	agents, err := s.ensureAgentCollections(users)
	if err != nil {
		return err
	}
	chats, err := s.ensureChatCollections(users)
	if err != nil {
		return err
	}
	if err := s.ensureSkillCollections(users, agents, chats); err != nil {
		return err
	}
	if err := s.ensureProjectCollections(users); err != nil {
		return err
	}
	automations, err := s.ensureAutomationCollections(users)
	if err != nil {
		return err
	}
	if err := s.ensureMiscCollections(users, automations); err != nil {
		return err
	}
	if err := s.ensureSeedCollections(); err != nil {
		return err
	}
	// NOTE: no admin user is seeded here. On a fresh install the first user
	// registers via the browser (presenting the setup token resolved in
	// main) and is promoted to admin by handleRegister.
	return nil
}

func (s *Store) ensureCoreCollections() (*core.Collection, error) {
	users, err := s.ensureUsersCollection()
	if err != nil {
		return nil, fmt.Errorf("ensure users: %w", err)
	}
	if _, err := s.ensureModelsCollection(); err != nil {
		return nil, fmt.Errorf("ensure models: %w", err)
	}
	if _, err := s.ensureUserModelAccessCollection(users); err != nil {
		return nil, fmt.Errorf("ensure user_model_access: %w", err)
	}
	if _, err := s.ensureInvitationsCollection(users); err != nil {
		return nil, fmt.Errorf("ensure invitations: %w", err)
	}
	if _, err := s.ensurePasswordResetsCollection(users); err != nil {
		return nil, fmt.Errorf("ensure password_resets: %w", err)
	}
	return users, nil
}

func (s *Store) ensureAgentCollections(users *core.Collection) (*core.Collection, error) {
	agents, err := s.ensureAgentsCollection(users)
	if err != nil {
		return nil, fmt.Errorf("ensure agents: %w", err)
	}
	// agents JSON bundle columns (tools/skills/knowledge/starter_prompts) for
	// DBs created before agent bundles existed; no-op on fresh installs.
	if err := s.migrateAgentsCollectionForBundles(agents); err != nil {
		return nil, fmt.Errorf("migrate agent bundles: %w", err)
	}
	return agents, nil
}

func (s *Store) ensureChatCollections(users *core.Collection) (*core.Collection, error) {
	// chats.agent_id: TextField (not Relation) so deleting an agent never
	// breaks existing chats — the stream falls back to the base prompt.
	chats, err := s.ensureChatsCollection(users)
	if err != nil {
		return nil, fmt.Errorf("ensure chats: %w", err)
	}
	if err := s.migrateChatsCollectionForAgents(chats); err != nil {
		return nil, fmt.Errorf("migrate chats agent_id: %w", err)
	}
	// chats.project_id: TextField (not Relation) so deleting a project never
	// breaks existing chats — the stream just loses the workspace tools.
	if err := s.migrateChatsCollectionForProjects(chats); err != nil {
		return nil, fmt.Errorf("migrate chats project_id: %w", err)
	}
	// chats.summary / summary_through: plain text columns for conversation
	// summarization (what the summary covers).
	if err := s.migrateChatsCollectionForSummary(chats); err != nil {
		return nil, fmt.Errorf("migrate chats summary: %w", err)
	}
	// chats.approval_mode: the chat's persisted permission choice.
	if err := s.migrateChatsCollectionForApprovalMode(chats); err != nil {
		return nil, fmt.Errorf("migrate chats approval_mode: %w", err)
	}
	// chats.pinned_plugins: persisted plugin selection.
	if err := s.migrateChatsCollectionForPinned(chats); err != nil {
		return nil, fmt.Errorf("migrate chats pinned selections: %w", err)
	}
	if _, err := s.ensureChatMessagesCollection(chats); err != nil {
		return nil, fmt.Errorf("ensure chat messages: %w", err)
	}
	if err := s.migrateChatsBlobToMessages(); err != nil {
		return nil, fmt.Errorf("migrate chats messages blob: %w", err)
	}
	if _, err := s.ensureChatArtifactsCollection(chats); err != nil {
		return nil, fmt.Errorf("ensure chat artifacts: %w", err)
	}
	return chats, nil
}

func (s *Store) ensureSkillCollections(users, agents, chats *core.Collection) error {
	if _, err := s.ensureSkillsCollection(users, agents); err != nil {
		return fmt.Errorf("ensure skills: %w", err)
	}
	if _, err := s.ensureUserSkillPrefsCollection(); err != nil {
		return fmt.Errorf("ensure user skill prefs: %w", err)
	}
	if _, err := s.ensureAttachmentsCollection(users, chats); err != nil {
		return fmt.Errorf("ensure attachments: %w", err)
	}
	return nil
}

func (s *Store) ensureProjectCollections(users *core.Collection) error {
	projects, err := s.ensureProjectsCollection(users)
	if err != nil {
		return fmt.Errorf("ensure projects: %w", err)
	}
	if _, err := s.ensureProjectFilesCollection(users, projects); err != nil {
		return fmt.Errorf("ensure project files: %w", err)
	}
	return nil
}

func (s *Store) ensureAutomationCollections(users *core.Collection) (*core.Collection, error) {
	automations, err := s.ensureAutomationsCollection(users)
	if err != nil {
		return nil, fmt.Errorf("ensure automations: %w", err)
	}
	if err := s.migrateAutomationsCollection(automations); err != nil {
		return nil, fmt.Errorf("migrate automations: %w", err)
	}
	return automations, nil
}

func (s *Store) ensureMiscCollections(users, automations *core.Collection) error {
	if _, err := s.ensureUsageDailyCollection(users); err != nil {
		return fmt.Errorf("ensure usage daily: %w", err)
	}
	if _, err := s.ensureMCPServersCollection(users); err != nil {
		return fmt.Errorf("ensure mcp servers: %w", err)
	}
	if _, err := s.ensureSkillFilesCollection(); err != nil {
		return fmt.Errorf("ensure skill files: %w", err)
	}
	if _, err := s.ensureAgentTasksCollection(users); err != nil {
		return fmt.Errorf("ensure agent tasks: %w", err)
	}
	if _, err := s.ensureBotGroupsCollection(users); err != nil {
		return fmt.Errorf("ensure bot groups: %w", err)
	}
	if _, err := s.ensureSpacesCollection(users); err != nil {
		return fmt.Errorf("ensure spaces: %w", err)
	}
	if err := s.ensureTelegramConfigCollection(); err != nil {
		return fmt.Errorf("ensure telegram config: %w", err)
	}
	if _, err := s.ensureMemoryProposalsCollection(users); err != nil {
		return fmt.Errorf("ensure memory proposals: %w", err)
	}
	if _, err := s.ensureUserMemoriesCollection(users); err != nil {
		return fmt.Errorf("ensure user memories: %w", err)
	}
	if _, err := s.ensureAutomationRunsCollection(automations); err != nil {
		return fmt.Errorf("ensure automation runs: %w", err)
	}
	if _, err := s.ensureNotificationsCollection(users); err != nil {
		return fmt.Errorf("ensure notifications: %w", err)
	}
	if _, err := s.ensureBoardItemsCollection(users); err != nil {
		return fmt.Errorf("ensure board items: %w", err)
	}
	if _, err := s.ensureSkillProposalsCollection(users); err != nil {
		return fmt.Errorf("ensure skill proposals: %w", err)
	}
	if _, err := s.ensureWaitsCollection(users); err != nil {
		return fmt.Errorf("ensure waits: %w", err)
	}
	if _, err := s.ensureAgentLogsCollection(users); err != nil {
		return fmt.Errorf("ensure agent logs: %w", err)
	}
	if _, err := s.ensureAgentDefaultsCollection(users); err != nil {
		return fmt.Errorf("ensure agent defaults: %w", err)
	}
	if err := s.ensureSkillGrantsCollections(users); err != nil {
		return fmt.Errorf("ensure skill grants: %w", err)
	}
	return nil
}

func (s *Store) ensureSeedCollections() error {
	if err := s.seedModels(); err != nil {
		return fmt.Errorf("seed models: %w", err)
	}
	if err := s.ensureProviderKeysCollection(); err != nil {
		return fmt.Errorf("ensure provider keys: %w", err)
	}
	if err := s.ensureTitleGenerationPolicyCollection(); err != nil {
		return fmt.Errorf("ensure title generation policy: %w", err)
	}
	if err := s.ensureDailyQuotaCollection(); err != nil {
		return fmt.Errorf("ensure daily quota config: %w", err)
	}
	if err := s.ensureContextPolicyCollection(); err != nil {
		return fmt.Errorf("ensure context policy config: %w", err)
	}
	if err := s.ensureWebSearchConfigCollection(); err != nil {
		return fmt.Errorf("ensure web search config: %w", err)
	}
	if err := s.ensureModelPresetsCollection(); err != nil {
		return fmt.Errorf("ensure model presets: %w", err)
	}
	if err := s.seedModelPresets(); err != nil {
		return fmt.Errorf("seed model presets: %w", err)
	}
	if err := s.ensurePromptOverridesCollection(); err != nil {
		return fmt.Errorf("ensure prompt overrides: %w", err)
	}
	return nil
}

// maxLongTextChars is the explicit ceiling for text fields that hold
// model- or user-authored documents (artifact bodies, skill instructions,
// conversation summaries).
//
// PocketBase v0.39+ treats a zero Max as "use the default limit" and that
// default is 5000 characters (see core/field_text.go ValidatePlainValue), so a
// field declared as `&core.TextField{Name: "content"}` silently rejects any
// document longer than 5000 chars. There is no "unlimited" sentinel (a negative
// Max fails the field settings validation), so we declare an explicit,
// effectively-unlimited ceiling instead.
const maxLongTextChars = 10_000_000

// adminRule restricts a collection to authenticated admins. It is the
// List/View/Create/Update/Delete rule for admin-only collections
// (provider keys, singleton configs, skills, MCP servers, ...).
const adminRule = "@request.auth.id != '' && @collection.users.id = @request.auth.id && @collection.users.role = 'admin'"

// latestSingletonRecord returns the most recent record of a singleton
// config collection (at most one is ever written), or nil,nil when none
// exists yet. Callers that upsert create a fresh record when it is nil.
func (s *Store) latestSingletonRecord(collection string) (*core.Record, error) {
	records, err := s.App.FindRecordsByFilter(collection, "", "-created", 1, 0)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, nil
	}
	return records[0], nil
}

func (s *Store) ensureField(collection *core.Collection, field core.Field) error {
	if existing := collection.Fields.GetByName(field.GetName()); existing != nil {
		return nil
	}
	collection.Fields.Add(field)
	return s.App.Save(collection)
}

// ensureFieldMax reconciles the Max of an existing text field. ensureField is a
// no-op for fields that already exist, so constraints tightened by an older
// schema (or by PocketBase's implicit 5000-char default) would otherwise stick
// forever.
func (s *Store) ensureFieldMax(collection *core.Collection, name string, max int) error {
	field, ok := collection.Fields.GetByName(name).(*core.TextField)
	if !ok {
		return nil
	}
	if field.Max == max {
		return nil
	}
	field.Max = max
	return s.App.Save(collection)
}

// indexSQL renders the CREATE INDEX statement exactly as
// core.Collection.AddIndex builds it, so ensureIndex can compare against
// the definitions already persisted in the collection.
func indexSQL(collection, name string, unique bool, columnsExpr, whereExpr string) string {
	stmt := "CREATE "
	if unique {
		stmt += "UNIQUE "
	}
	stmt += "INDEX `" + name + "` ON `" + collection + "` (" + columnsExpr + ")"
	if whereExpr != "" {
		stmt += " WHERE " + whereExpr
	}
	return stmt
}

// ensureIndex reconciles one index definition on an existing collection.
// AddIndex calls at creation time never re-run for collections that already
// exist (the ensure* functions return them as-is), so a wrong definition
// persisted by an older binary would stick forever without this. No-op when
// the expected definition is already present. On Save failure the previous
// index list is restored so callers never see a mutated-but-unsaved schema.
func (s *Store) ensureIndex(c *core.Collection, name string, unique bool, columnsExpr, whereExpr string) error {
	expected := indexSQL(c.Name, name, unique, columnsExpr, whereExpr)
	if slices.Contains(c.Indexes, expected) {
		return nil
	}
	prev := slices.Clone(c.Indexes)
	c.AddIndex(name, unique, columnsExpr, whereExpr)
	if err := s.App.Save(c); err != nil {
		c.Indexes = prev
		return err
	}
	return nil
}

// dropIndex removes a named index from a collection (migration helper for
// replacing a superseded definition). No-op when the index is absent.
func (s *Store) dropIndex(c *core.Collection, name string) error {
	needle := "`" + name + "`"
	prev := slices.Clone(c.Indexes)
	var kept []string
	for _, idx := range prev {
		if strings.Contains(idx, needle) {
			continue
		}
		kept = append(kept, idx)
	}
	if len(kept) == len(prev) {
		return nil
	}
	c.Indexes = kept
	if err := s.App.Save(c); err != nil {
		c.Indexes = prev
		return err
	}
	return nil
}

// oldestAdminID returns the ID of the earliest-created admin user, or ""
// when no admin exists yet. Legacy global rows (MCP servers, skills created
// before per-user ownership) are reassigned to that user during migration.
func (s *Store) oldestAdminID() (string, error) {
	records, err := s.App.FindRecordsByFilter(UsersCollection, "role = {:role}", "+created", 1, 0, dbx.Params{"role": RoleAdmin})
	if err != nil {
		return "", err
	}
	if len(records) == 0 {
		return "", nil
	}
	return records[0].Id, nil
}

// ensureIndexBestEffort is ensureIndex for unique indexes whose creation can
// fail on pre-existing duplicate rows (the constraint was never enforced
// before). A failure keeps the old index and logs instead of blocking
// startup; dedupe the rows and restart to apply it.
func (s *Store) ensureIndexBestEffort(c *core.Collection, name string, unique bool, columnsExpr, whereExpr string) {
	if err := s.ensureIndex(c, name, unique, columnsExpr, whereExpr); err != nil {
		slog.Warn("failed to migrate collection index; keeping existing definition", "collection", c.Name, "index", name, "err", err)
	}
}

func addSystemDateFields(c *core.Collection) {
	if c.Fields.GetByName("created") == nil {
		c.Fields.Add(&core.AutodateField{Name: "created", OnCreate: true})
	}
	if c.Fields.GetByName("updated") == nil {
		c.Fields.Add(&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true})
	}
}
