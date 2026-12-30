package contacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/config"
)

type sampleDirectory struct {
	people []Contact
	tree   []Department
	links  map[string][]Membership
	wait   func()
}

func (d sampleDirectory) Contacts(context.Context) ([]Contact, []Department, map[string][]Membership, error) {
	if d.wait != nil {
		d.wait()
	}
	return d.people, d.tree, d.links, nil
}
func (d sampleDirectory) sync(ctx context.Context, cfg *config.Config) error {
	_, err := LoginSync(ctx, cfg, "ticket", func() (Fetcher, error) { return d, nil })
	return err
}
func sampleAccount(t *testing.T) (*config.Config, sampleDirectory) {
	c, d, m := exampleDirectory()
	return &config.Config{EnvFile: filepath.Join(t.TempDir(), ".env"), Phone: "account-a", OrgID: d[0].DepartmentID, OwnContactID: "u-2"}, sampleDirectory{c, d, m, nil}
}

func TestLateRefreshAndDetails(t *testing.T) {
	cfg, dir := sampleAccount(t)
	dir.people[0].PhoneNumber = ""
	if err := dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	ready, release := make(chan struct{}), make(chan struct{})
	old := dir
	old.people = old.people[1:]
	old.links = nil
	old.wait = func() { close(ready); <-release }
	done := make(chan error)
	go func() { done <- old.sync(t.Context(), cfg) }()
	<-ready
	if err := dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; !errors.Is(err, errStale) {
		t.Fatalf("旧响应：%v", err)
	}
	people := func() []Person {
		reader, err := OpenReader(cfg.ContactPath())
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		snap, err := reader.LoadFor(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return snap.PeopleWithoutKnownPhone()
	}
	stale := people()[0]
	detail := &UserDetail{UserID: "u-1", OrgID: cfg.OrgID, Phone: "13800000003"}
	old.wait = nil
	bulk, err := OpenPhoneBackfillSync(cfg, 0, func(string) (*UserDetail, error) {
		if err := old.sync(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
		return detail, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved, failed, err := bulk(); saved != 0 || failed != 1 || err != nil {
		t.Fatalf("%d/%d %v", saved, failed, err)
	}
	if err = dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err = stale.ResolvePhoneNumber(detail, cfg); !errors.Is(err, errStale) {
		t.Fatal(err)
	}
	if err = FillMissingPhones(cfg, people(), func(*config.Config) (FetchUserDetailFunc, error) {
		return func(string) (*UserDetail, error) {
			if err := ClearCache(cfg); err != nil {
				t.Fatal(err)
			}
			return detail, nil
		}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(DataPath(cfg.ContactPath())); !os.IsNotExist(err) {
		t.Fatal("清理后不应重建")
	}
	if err = dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err = stale.ResolvePhoneNumber(detail, cfg); !errors.Is(err, errStale) {
		t.Fatal(err)
	}
	if len(people()) != 1 {
		t.Fatal("旧响应覆盖了重建目录")
	}
}

func TestDirectoryIntegrityAndCancellation(t *testing.T) {
	cfg, dir := sampleAccount(t)
	if err := dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"code":200,"data":[{"userId":"u-1"},{}]}`,
		`{"code":200,"hasNext":true,"data":[{"userId":"u-1"}]}`,
		`{"code":200,"total":2,"data":[{"userId":"u-1"}]}`,
	} {
		if _, err := parseContacts([]byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
	for _, bad := range []sampleDirectory{
		{dir.people[:1], dir.tree, dir.links, nil},
		{dir.people, append(dir.tree, Department{DepartmentID: "extra"}), nil, nil},
		{dir.people, []Department{{DepartmentID: "other"}}, nil, nil},
		{dir.people, append(dir.tree, Department{DepartmentID: "loop", ParentID: "loop"}), nil, nil},
	} {
		if bad.sync(t.Context(), cfg) == nil {
			t.Fatal("接受残缺目录")
		}
	}
	store, err := OpenStore(cfg.ContactPath())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithCancel(t.Context())
	syncer := NewTestingSyncer(dir, func() (StoreAPI, error) { cancel(); return store, nil }, func(StoreAPI) {})
	syncer.SetSyncIdentity(Identity{cfg.AccountKey(), cfg.OrgID})
	if _, err = syncer.Sync(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	store.now = func() time.Time { cancel(); return testStart }
	if _, _, err = store.SetConfirmedSyncContext(ctx, Identity{cfg.AccountKey(), cfg.OrgID}, dir.people[:1], dir.tree, nil, time.Now()); err == nil {
		t.Fatal("提交前取消必须回滚")
	}
	info, err := InspectCache(cfg, testStart)
	if err != nil || info.Runs != 1 || info.Contacts != 2 {
		t.Fatalf("%+v %v", info, err)
	}
}

func TestOrganizationRetentionAndClear(t *testing.T) {
	cfg, dir := sampleAccount(t)
	if err := dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	other := cfg.Clone()
	other.OrgID = "other"
	next := sampleDirectory{people: []Contact{{ContactID: "u-1"}}, tree: []Department{{DepartmentID: other.OrgID}}}
	for range 7 {
		if err := next.sync(t.Context(), other); err != nil {
			t.Fatal(err)
		}
	}
	info, err := InspectCache(other, testStart)
	if err != nil || info.CachedPhones != 0 || info.Runs != retainedRuns || info.Snapshots != retainedSnapshots {
		t.Fatalf("%+v %v", info, err)
	}
	if ClearCache(cfg) == nil {
		t.Fatal("拒绝过时组织")
	}
	if err = dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	diff, err := LoadLatestDiff(cfg)
	if err != nil || diff.Baseline || len(diff.Items) != 0 {
		t.Fatalf("%+v %v", diff, err)
	}
	if err = ClearCache(cfg); err != nil {
		t.Fatal(err)
	}
	if diff, err = LoadLatestDiff(other); err != nil || diff.Baseline {
		t.Fatalf("其他组织历史丢失 %v", err)
	}
}

func TestOldCacheReadOnlyAndMigration(t *testing.T) {
	cfg, dir := sampleAccount(t)
	path := DataPath(cfg.ContactPath())
	if _, err := InspectCache(cfg, testStart); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("只读查询创建目录")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE contacts(contact_id TEXT,phone_number TEXT);
 CREATE TABLE contact_members(contact_id TEXT);CREATE TABLE departments(department_id TEXT,parent_id TEXT);
 CREATE TABLE contact_phones(user_id TEXT PRIMARY KEY,phone_number TEXT,resolved_at TEXT);
 INSERT INTO contacts VALUES('u-1',''); INSERT INTO contact_phones VALUES('old','13800000000','');`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := InspectCache(cfg, testStart)
	if err != nil || info.IsKnown() || info.Contacts != 1 || info.CachedPhones != 1 || info.CanClear {
		t.Fatalf("%+v %v", info, err)
	}
	if err = ClearCache(cfg); err == nil {
		t.Fatal("旧库不可清理")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("查询修改了旧库")
	}
	if err = dir.sync(t.Context(), cfg); err == nil {
		t.Fatal("残缺旧表无法写入，不应成功")
	}
}

func TestDepartmentDiffRoundTripAndDamage(t *testing.T) {
	cfg, dir := sampleAccount(t)
	if err := dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	dir.tree = append(dir.tree, Department{DepartmentID: "team", DepartmentName: "示例", ParentID: cfg.OrgID})
	dir.tree[1].ParentID = "team"
	dir.tree[1].DepartmentName = "示例"
	dir.people[0].UserName = "13800000003"
	dir.links["u-1"] = []Membership{{DepartmentID: "team", DepartmentName: "示例"}}
	if err := dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	diff, err := LoadLatestDiff(cfg)
	payload, _ := json.Marshal(diff)
	if err != nil || !strings.Contains(diff.Text(), "2 → 3") || !strings.Contains(string(payload), `"parentId":"team"`) || strings.Contains(string(payload), "13800000003") {
		t.Fatalf("%s %v", payload, err)
	}
	if !membershipChanged([]Membership{{DepartmentID: "a"}}, []Membership{{DepartmentID: "b"}}) {
		t.Fatal("空名称换部门")
	}
	db, err := database(DataPath(cfg.ContactPath()), "rw")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("DELETE FROM contact_snapshot_people WHERE run_id=2 AND contact_id='u-1'"); err != nil {
		t.Fatal(err)
	}
	if err = dir.sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if diff, err = LoadLatestDiff(cfg); err != nil || !diff.Baseline {
		t.Fatal("缺损快照不能推断变化")
	}
	if _, err = db.Exec("UPDATE contact_snapshot_people SET departments='broken' WHERE run_id=3"); err != nil {
		t.Fatal(err)
	}
	if dir.sync(t.Context(), cfg) == nil {
		t.Fatal("快照损坏未报错")
	}
}
