package db

import (
	"context"
	"io/fs"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	coredb "github.com/andrewmyhre/go-web-base/core/db"
	"github.com/jackc/pgx/v5"
)

const (
	defaultOrg = "00000000-0000-4000-8000-000000000001"
	otherOrg   = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	projDef    = "33333333-3333-4333-8333-333333333333"
)

// TestMigrateKeepsTwoLedgers: core's migration (casbin_rule) is recorded in
// goose_db_version and huddle-go's migrations in goose_app_version, which
// both start at version 1, so the two sequences cannot collide.
func TestMigrateKeepsTwoLedgers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := testSchema(t)
	pool := testPool(t, cfg)
	migrateUp(t, cfg)
	// Core's ledger holds its one migration; the app's holds the baseline and
	// the migrations after it (000002, IMM-2025; 000003, IMM-2024; 000005, IMM-2413; 000006, IMM-2417; 000007, IMM-2452; 000008, IMM-2455; 000009, IMM-2461; 000010, IMM-2464; 000011, IMM-2457; 000012, IMM-2482; 000013, IMM-2483; 000014, IMM-2486; 000015, IMM-2495; 000016, IMM-2505; 000017, IMM-2538; 000018, IMM-2538; 000019, IMM-2560; 000020, IMM-2581; 000021, IMM-2585; 000022, IMM-2566; 000023, IMM-2567; 000024, IMM-2579; 000025, IMM-2619; 000026, IMM-2618; 000027, IMM-2610; 000028, IMM-2606; 000029, IMM-2652; 000030, IMM-2194; 000031, IMM-2468; 000032, IMM-2663; 000033, IMM-2673; 000034, IMM-2702; 000035, IMM-2708; 000036, IMM-2710; 000037, IMM-2725; 000038, IMM-2716; 000039, IMM-2718; 000040, IMM-2753; 000041, IMM-2741; 000042, IMM-2733; 000043, IMM-2754; 000045, IMM-2761; 000046, IMM-2728; 000047, IMM-2742; 000048, IMM-2730; 000049, IMM-2762; 000050, IMM-2747; 000051, IMM-2744; 000052, IMM-2740; 000053, IMM-2749; 000054, IMM-2780; 000055, IMM-2802; 000056, IMM-2830; 000057, IMM-2837; 000058, IMM-2839; 000059, IMM-2849; 000060, IMM-2842; 000061, IMM-2870; 000062, IMM-2871; 000063, IMM-2876; 000064, IMM-2877; 000065, IMM-2883; 000066, IMM-2878; 000067, IMM-2905; 000068, IMM-2906; 000069, IMM-2914; 000070, IMM-2890; 000071, IMM-2891; 000072, IMM-2921; 000073, IMM-2893; 000074, IMM-2892; 000075, IMM-2927; 000076, IMM-2928; 000077, IMM-2931; 000078, IMM-2690; 000079, IMM-2028; 000080, IMM-2952; 000081, IMM-2029; 000082, IMM-2030; 000083, IMM-2956; 000084, IMM-2958; 000085, IMM-2959; 000086, IMM-2994; 000087, IMM-2998, 000088, IMM-2997; 000089, IMM-3001; 000090, IMM-3002; 000091, IMM-3025; 000092, IMM-3029; 000093, IMM-2981; 000096, IMM-2983; 000097, IMM-2954; 000099, IMM-3037; 000100, IMM-3040; 000101, IMM-3034; 000102, IMM-3057; 000103, IMM-3053; 000104, IMM-3006; 000105, IMM-3060; 000106, IMM-3064; 000107, IMM-3108; 000108, IMM-3094; 000109, IMM-3094; 000110, IMM-3109; 000111, IMM-3087; 000112, IMM-3091; 000113, IMM-3113; 000114, IMM-3115; 000115, IMM-3136; 000116, IMM-3150; 000117, IMM-3173; 000118, IMM-3164; 000119, IMM-3176; 000120, IMM-3165; 000121, IMM-3170; 000122, IMM-3166; 000123, IMM-3179; 000124, IMM-3177; 000125, IMM-3193; 000126, IMM-3217; 000127, IMM-3220; 000128, IMM-3222; 000129, IMM-3235; 000130, IMM-3233; 000131, IMM-3258; 000132, IMM-3299; 000133, IMM-3301; 000134, IMM-3318; 000135, IMM-3326; 000136, IMM-3353; 000137, IMM-3361; 000138, IMM-3366; 000139, IMM-3368; 000140, IMM-3370; 000141, IMM-3416; 000142, IMM-3417; 000143, IMM-3407; 000144, IMM-3436; 000145, IMM-3450; 000146, IMM-3462; 000147, IMM-3461; 000148, IMM-3464; 000149, IMM-3488; 000150, IMM-3494; 000151, IMM-3525; 000152, IMM-3526; 000153, IMM-3527; 000154, IMM-3530; 000155, IMM-3572; 000156, IMM-3623; 000157, IMM-3624; 000158, IMM-3637; 000159, IMM-3204; 000160, IMM-3673; 000161, IMM-3671; 000162, IMM-3675).
	for table, want := range map[string]string{"goose_db_version": "1", "goose_app_version": "1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34,35,36,37,38,39,40,41,42,43,45,46,47,48,49,50,51,52,53,54,55,56,57,58,59,60,61,62,63,64,65,66,67,68,69,70,71,72,73,74,75,76,77,78,79,80,81,82,83,84,85,86,87,88,89,90,91,92,93,96,97,99,100,101,102,103,104,105,106,107,108,109,110,111,112,113,114,115,116,117,118,119,120,121,122,123,124,125,126,127,128,129,130,131,132,133,134,135,136,137,138,139,140,141,142,143,144,145,146,147,148,149,150,151,152,153,154,155,156,157,158,159,160,161,162"} {
		var versions string
		if err := pool.QueryRow(ctx,
			`SELECT coalesce(string_agg(version_id::text, ',' ORDER BY version_id), '') FROM `+table+` WHERE version_id > 0 AND is_applied`).Scan(&versions); err != nil {
			t.Fatalf("read %s: %v", table, err)
		}
		if versions != want {
			t.Errorf("%s holds versions %q, want %q", table, versions, want)
		}
	}
	// casbin_rule belongs to core's ledger: the baseline must not create it.
	body, err := fs.ReadFile(AppMigration().FS, "000001_baseline.sql")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToUpper(string(body)), "CREATE TABLE CASBIN_RULE") {
		t.Error("the baseline creates casbin_rule, which core's migration owns")
	}
}

// TestMigrateAfterCoreAlone: a database that only core has migrated (version
// 1 in goose_db_version, no app ledger) takes the baseline.
func TestMigrateAfterCoreAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := testSchema(t)
	pool := testPool(t, cfg)
	if err := coredb.MigrateWithConfig(ctx, cfg.ConnConfig); err != nil {
		t.Fatalf("core alone: %v", err)
	}
	migrateUp(t, cfg)
	if !tableExists(t, pool, schemaName(cfg), "providers") {
		t.Error("providers missing after the baseline over a core-only database")
	}
}

// TestMigrateRefusesTheOldLedger: a database whose goose_db_version records
// the old 33 migrations fails loudly before anything runs, and nothing is
// created: no app ledger, no table.
func TestMigrateRefusesTheOldLedger(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := testSchema(t)
	pool := testPool(t, cfg)
	for _, q := range []string{
		`CREATE TABLE goose_db_version (id serial PRIMARY KEY, version_id bigint NOT NULL, is_applied boolean NOT NULL, tstamp timestamp DEFAULT now())`,
		`INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, true), (1, true), (2, true), (33, true)`,
		`CREATE TABLE providers (id uuid PRIMARY KEY)`, // the old schema's tables
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("seed the old ledger: %v", err)
		}
	}
	err := MigrateWithConfig(ctx, cfg.ConnConfig)
	if err == nil || !strings.Contains(err.Error(), "goose_app_version") || !strings.Contains(err.Error(), "old 33 migrations") {
		t.Fatalf("migrate over the old ledger = %v, want a refusal naming the old migrations", err)
	}
	for _, table := range []string{"goose_app_version", "casbin_rule"} {
		if tableExists(t, pool, schemaName(cfg), table) {
			t.Errorf("%s exists after the refusal; nothing should have run", table)
		}
	}
}

// TestMigrateToleratesNewerCoreMigrations: a healthy database whose core
// ledger has moved past version 1 (core adds a migration) is not refused.
func TestMigrateToleratesNewerCoreMigrations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := testSchema(t)
	pool := testPool(t, cfg)
	migrateUp(t, cfg)
	if _, err := pool.Exec(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (2, true)`); err != nil {
		t.Fatal(err)
	}
	if err := refuseOldLedger(ctx, cfg.ConnConfig); err != nil {
		t.Fatalf("a healthy database was refused as the old ledger: %v", err)
	}
}

// TestBaselineConstraints pins constraints the squash carried over.
func TestBaselineConstraints(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := migratedPool(t)
	const org2 = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	for _, q := range []string{
		`INSERT INTO organizations (id, slug, name, created_by) VALUES ('` + otherOrg + `', 'alpha', 'A', 'u1')`,
		`INSERT INTO organizations (id, slug, name, created_by) VALUES ('` + org2 + `', 'beta', 'B', 'u1')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("instance_bootstrap holds one row with id true", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `INSERT INTO instance_bootstrap (id, admin_subject) VALUES (true, 'a')`); err != nil {
			t.Fatalf("first row: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO instance_bootstrap (id, admin_subject) VALUES (true, 'b')`); sqlState(err) != "23505" {
			t.Errorf("second row: %v, want a unique violation", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO instance_bootstrap (id, admin_subject) VALUES (false, 'c')`); err == nil || !strings.Contains(err.Error(), "instance_bootstrap_id_check") {
			t.Errorf("id false: %v, want instance_bootstrap_id_check", err)
		}
	})
	t.Run("project slugs are unique per organization", func(t *testing.T) {
		ins := func(id, org string) error {
			_, err := pool.Exec(ctx, `INSERT INTO projects (id, slug, name, created_by, restrict_providers, organization_id) VALUES ($1, 'web', 'Web', 'u1', false, $2)`, id, org)
			return err
		}
		if err := ins("33333333-3333-4333-8333-333333333331", otherOrg); err != nil {
			t.Fatal(err)
		}
		if err := ins("33333333-3333-4333-8333-333333333332", org2); err != nil {
			t.Errorf("same slug in another organization: %v", err)
		}
		if err := ins("33333333-3333-4333-8333-333333333333", otherOrg); err == nil || !strings.Contains(err.Error(), "projects_organization_id_slug_key") {
			t.Errorf("same slug in the same organization: %v, want projects_organization_id_slug_key", err)
		}
	})
}

// TestCasbinSchemaMatchesCore: db/schema/casbin_rule.sql, which exists only
// so sqlc can type the casbin queries, is core's own migration.
func TestCasbinSchemaMatchesCore(t *testing.T) {
	t.Parallel()
	core, err := fs.ReadFile(coredb.CoreMigration().FS, "000001_create_casbin_rule.sql")
	if err != nil {
		t.Fatal(err)
	}
	mine, err := os.ReadFile("schema/casbin_rule.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, _ := strings.Cut(string(core), "-- +goose Down")
	if got, want := sqlBody(string(mine)), sqlBody(up); got != want || want == "" {
		t.Errorf("db/schema/casbin_rule.sql differs from core's migration:\n got: %q\nwant: %q", got, want)
	}
}

// sqlBody is s without comment lines, goose markers and blank lines.
func sqlBody(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "--") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// TestMigrateTwoReplicasOneDatabase starts two migrations of one fresh schema
// at once, as two API replicas do. Both must succeed, and the ledgers must
// hold each migration exactly once with the schema in place.
func TestMigrateTwoReplicasOneDatabase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := testSchema(t)
	pool := testPool(t, cfg)

	const replicas = 2
	start := make(chan struct{})
	errs := make(chan error, replicas)
	var wg sync.WaitGroup
	for range replicas {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- MigrateWithConfig(ctx, cfg.ConnConfig.Copy())
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent migrate: %v", err)
		}
	}

	matches, err := fs.Glob(AppMigration().FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	wantApp := len(matches)
	var total, distinct int
	if err := pool.QueryRow(ctx,
		`SELECT count(*), count(DISTINCT version_id) FROM goose_app_version WHERE version_id > 0 AND is_applied`).Scan(&total, &distinct); err != nil {
		t.Fatalf("read goose_app_version: %v", err)
	}
	if total != wantApp || distinct != wantApp {
		t.Errorf("goose_app_version holds %d applied rows (%d distinct), want %d each", total, distinct, wantApp)
	}
	var coreRows int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM goose_db_version WHERE version_id = 1 AND is_applied`).Scan(&coreRows); err != nil {
		t.Fatalf("read goose_db_version: %v", err)
	}
	if coreRows != 1 {
		t.Errorf("goose_db_version holds core's migration %d times, want 1", coreRows)
	}
	for _, table := range []string{"providers", "casbin_rule"} {
		if !tableExists(t, pool, schemaName(cfg), table) {
			t.Errorf("%s missing after two concurrent migrations", table)
		}
	}
}

// TestMigrateWaitsForMigrationLock holds migrateLockKey on another connection
// and checks that a migration blocks until the lock is released, then runs.
func TestMigrateWaitsForMigrationLock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := testSchema(t)
	pool := testPool(t, cfg)

	holder, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatalf("connect holder: %v", err)
	}
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	if _, err := holder.Exec(ctx, "SELECT pg_advisory_lock($1)", migrateLockKey); err != nil {
		t.Fatalf("hold migration lock: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- MigrateWithConfig(ctx, cfg.ConnConfig.Copy()) }()
	select {
	case err := <-done:
		t.Fatalf("migrate ran while the lock was held (err %v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	if tableExists(t, pool, schemaName(cfg), "goose_app_version") {
		t.Fatal("migration touched the database while the lock was held")
	}
	if _, err := holder.Exec(ctx, "SELECT pg_advisory_unlock($1)", migrateLockKey); err != nil {
		t.Fatalf("release migration lock: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("migrate after release: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("migrate did not finish after the lock was released")
	}
}
