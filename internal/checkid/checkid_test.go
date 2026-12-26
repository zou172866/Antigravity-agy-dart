package checkid

import "testing"

func TestExtractCheckIdentityConsumeUnknownLongFlagValues(t *testing.T) {
	id := ExtractCheckIdentity("test", "verify", "node verify.mjs --mode full")
	if id.IsBroad {
		t.Fatalf("expected node verify.mjs --mode full to preserve script identity, got %+v", id)
	}
	if id.CheckKey != "test:node:verify.mjs" {
		t.Fatalf("expected CheckKey test:node:verify.mjs, got %q", id.CheckKey)
	}
	idQuick := ExtractCheckIdentity("test", "verify", "node verify.mjs --mode quick")
	if !DoesPassResolveFailure(idQuick, id) {
		t.Fatalf("expected node verify.mjs --mode quick to resolve --mode full")
	}
	idOther := ExtractCheckIdentity("test", "verify", "node other.mjs --mode full")
	if DoesPassResolveFailure(idOther, id) {
		t.Fatalf("node other.mjs must NOT resolve node verify.mjs")
	}
	narrow := ExtractCheckIdentity("test", "verify", "go test ./internal/hooks -run TestFoo")
	if narrow.IsBroad {
		t.Fatalf("expected targeted go test to be narrow, got %+v", narrow)
	}
	broad := ExtractCheckIdentity("test", "all", "go test ./...")
	if !broad.IsBroad {
		t.Fatalf("expected go test ./... to be broad, got %+v", broad)
	}
	if !DoesPassResolveFailure(broad, narrow) {
		t.Fatalf("expected broad go test pass to resolve narrow go test failure")
	}
}

func TestDoesPassResolveFailureDirectoryScoping(t *testing.T) {
	cwdA := CheckDirectoryKey("packages/A", "/repo")
	cwdB := CheckDirectoryKey("packages/B", "/repo")
	if cwdA == "" || cwdB == "" || cwdA == cwdB {
		t.Fatalf("expected distinct non-empty directory keys, got %q and %q", cwdA, cwdB)
	}
	failA := ExtractCheckIdentityWithCwd("test", "suite", "node --test tests/payments.test.js", cwdA)
	passB := ExtractCheckIdentityWithCwd("test", "suite", "node --test tests/payments.test.js", cwdB)
	broadB := ExtractCheckIdentityWithCwd("test", "all", "node --test", cwdB)
	passA := ExtractCheckIdentityWithCwd("test", "suite", "node --test tests/payments.test.js", cwdA)

	if DoesPassResolveFailure(passB, failA) {
		t.Fatalf("identical command in packages/B must NOT resolve failure in packages/A")
	}
	if DoesPassResolveFailure(broadB, failA) {
		t.Fatalf("broad pass in packages/B must NOT resolve failure in packages/A")
	}
	if !DoesPassResolveFailure(passA, failA) {
		t.Fatalf("identical command in packages/A must resolve failure in packages/A")
	}
}

func TestWindowsBackslashPathNormalization(t *testing.T) {
	idBack := ExtractCheckIdentity("test", "suite", `node --test tests\a.test.js`)
	idFwd := ExtractCheckIdentity("test", "suite", `node --test tests/a.test.js`)
	if idBack.CheckKey != idFwd.CheckKey {
		t.Fatalf("expected identical CheckKey for backslash vs forward-slash: %q vs %q", idBack.CheckKey, idFwd.CheckKey)
	}
	if len(idBack.PathTargets) != 1 || idBack.PathTargets[0] != "tests/a.test.js" {
		t.Fatalf("expected normalized PathTargets [tests/a.test.js], got %+v", idBack.PathTargets)
	}
}

func TestLeadingCdDirectoryScoping(t *testing.T) {
	idA := ExtractCheckIdentityWithCwd("test", "suite", `cd pkgA && node --test tests/a.test.js`, "/repo")
	idB := ExtractCheckIdentityWithCwd("test", "suite", `cd pkgB && node --test tests/a.test.js`, "/repo")
	if idA.CheckKey == idB.CheckKey {
		t.Fatalf("expected distinct CheckKey for cd pkgA vs cd pkgB, both got %q", idA.CheckKey)
	}
	if DoesPassResolveFailure(idB, idA) {
		t.Fatalf("cd pkgB pass must NOT resolve cd pkgA failure")
	}
	idPushdA := ExtractCheckIdentityWithCwd("test", "suite", `pushd pkgA && node --test tests/a.test.js`, "/repo")
	if idPushdA.CheckKey != idA.CheckKey {
		t.Fatalf("expected pushd pkgA to match cd pkgA: %q vs %q", idPushdA.CheckKey, idA.CheckKey)
	}
	idPsA := ExtractCheckIdentityWithCwd("test", "suite", `Set-Location pkgA; node --test tests/a.test.js`, "/repo")
	if idPsA.CheckKey != idA.CheckKey {
		t.Fatalf("expected Set-Location pkgA to match cd pkgA: %q vs %q", idPsA.CheckKey, idA.CheckKey)
	}
}

func TestCheckKeyNodeParity(t *testing.T) {
	ws := t.TempDir()
	cwdKey := CheckDirectoryKey(ws, "")
	if len(cwdKey) != 4+32+1 {
		t.Fatalf("expected cwd:<32hex>: prefix, got %q", cwdKey)
	}
	id := ExtractCheckIdentityWithCwd("test", "", "node --test tests/a.test.js", ws)
	want := cwdKey + "test:node-test:tests/a.test.js"
	if id.CheckKey != want {
		t.Fatalf("checkKey mismatch: got %q, want %q", id.CheckKey, want)
	}
	broad := ExtractCheckIdentityWithCwd("test", "", "node --test", ws)
	wantBroad := cwdKey + "test:node-test:*"
	if broad.CheckKey != wantBroad {
		t.Fatalf("broad checkKey mismatch: got %q, want %q", broad.CheckKey, wantBroad)
	}
}

func TestScriptIdentitySeparation(t *testing.T) {
	cases := []struct {
		name string
		a    string
		b    string
	}{
		{"node", "node scripts/check1.mjs", "node scripts/check2.mjs"},
		{"node-flags", "node --no-warnings scripts/check1.mjs", "node --no-warnings scripts/check2.mjs"},
		{"python", "python scripts/check1.py", "python scripts/check2.py"},
		{"python3", "python3 -u scripts/check1.py", "python3 -u scripts/check2.py"},
		{"tsx", "tsx scripts/check1.ts", "tsx scripts/check2.ts"},
		{"ts-node", "ts-node scripts/check1.ts", "ts-node scripts/check2.ts"},
		{"bun", "bun scripts/check1.ts", "bun scripts/check2.ts"},
		{"deno", "deno run scripts/check1.ts", "deno run scripts/check2.ts"},
		{"go-run", "go run scripts/check1.go", "go run scripts/check2.go"},
	}
	for _, tc := range cases {
		idA := ExtractCheckIdentity("test", "", tc.a)
		idB := ExtractCheckIdentity("test", "", tc.b)
		if idA.CheckKey == idB.CheckKey {
			t.Errorf("%s: expected distinct CheckKey for %q vs %q, both got %q", tc.name, tc.a, tc.b, idA.CheckKey)
		}
		if DoesPassResolveFailure(idA, idB) {
			t.Errorf("%s: %q must NOT resolve %q", tc.name, tc.a, tc.b)
		}
	}
}

func TestChainedDirectoryTransitions(t *testing.T) {
	idChained := ExtractCheckIdentityWithCwd("test", "", "cd a && npm test && cd ../b && npm test", "/repo")
	idOnlyA := ExtractCheckIdentityWithCwd("test", "", "cd a && npm test", "/repo")
	idDirectA := ExtractCheckIdentityWithCwd("test", "", "npm test", "/repo/a")
	idOnlyB := ExtractCheckIdentityWithCwd("test", "", "cd b && npm test", "/repo")
	idDirectB := ExtractCheckIdentityWithCwd("test", "", "npm test", "/repo/b")

	if idChained.CheckKey != idOnlyB.CheckKey || idChained.CheckKey != idDirectB.CheckKey {
		t.Fatalf("expected chained command to resolve to dir b (%q), got %q", idDirectB.CheckKey, idChained.CheckKey)
	}
	if DoesPassResolveFailure(idOnlyA, idChained) || DoesPassResolveFailure(idDirectA, idChained) {
		t.Fatalf("passing in dir a must NOT resolve chained failure in dir b")
	}

	// cd -, pushd/popd, and subshell isolation
	idCdDash := ExtractCheckIdentityWithCwd("test", "", "cd a && cd ../b && cd - && npm test", "/repo")
	if idCdDash.CheckKey != idDirectA.CheckKey {
		t.Fatalf("expected cd - to return to dir a (%q), got %q", idDirectA.CheckKey, idCdDash.CheckKey)
	}
	idPopd := ExtractCheckIdentityWithCwd("test", "", "pushd a && npm test && popd && npm test", "/repo")
	idRoot := ExtractCheckIdentityWithCwd("test", "", "npm test", "/repo")
	if idPopd.CheckKey != idRoot.CheckKey {
		t.Fatalf("expected pushd/popd to return to root (%q), got %q", idRoot.CheckKey, idPopd.CheckKey)
	}
	idSubshell := ExtractCheckIdentityWithCwd("test", "", "(cd a && npm test) && npm test", "/repo")
	if idSubshell.CheckKey != idRoot.CheckKey {
		t.Fatalf("expected subshell cd to stay scoped inside parens (%q), got %q", idRoot.CheckKey, idSubshell.CheckKey)
	}
	idPushPopLoc := ExtractCheckIdentityWithCwd("test", "", `Push-Location "pkg a"; npm test; Pop-Location; npm test`, "/repo")
	if idPushPopLoc.CheckKey != idRoot.CheckKey {
		t.Fatalf("expected Push-Location/Pop-Location to return to root (%q), got %q", idRoot.CheckKey, idPushPopLoc.CheckKey)
	}
}

func TestNodeEvalAndPrintNarrowIdentity(t *testing.T) {
	checkScript := ExtractCheckIdentity("test", "", "node scripts/check1.mjs")
	for _, cmd := range []string{
		`node --eval "1+1"`,
		`node --print "42"`,
		`node --eval="1+1"`,
		`node --print="42"`,
		`node -e "1+1"`,
		`node -p "42"`,
	} {
		id := ExtractCheckIdentity("test", "", cmd)
		if id.IsBroad {
			t.Errorf("%q: expected IsBroad == false, got true (CheckKey=%q)", cmd, id.CheckKey)
		}
		if DoesPassResolveFailure(id, checkScript) {
			t.Errorf("%q (key=%q) must NOT resolve %q (key=%q)", cmd, id.CheckKey, "node scripts/check1.mjs", checkScript.CheckKey)
		}
	}
}

func TestNodeEntrypointArgumentOrderDistinct(t *testing.T) {
	idAB := ExtractCheckIdentity("test", "", "node a.mjs b.mjs")
	idBA := ExtractCheckIdentity("test", "", "node b.mjs a.mjs")
	if idAB.CheckKey == idBA.CheckKey {
		t.Fatalf("node a.mjs b.mjs and node b.mjs a.mjs must have distinct CheckKeys, both got %q", idAB.CheckKey)
	}
	if DoesPassResolveFailure(idAB, idBA) {
		t.Fatalf("node a.mjs b.mjs must NOT resolve node b.mjs a.mjs")
	}
	if DoesPassResolveFailure(idBA, idAB) {
		t.Fatalf("node b.mjs a.mjs must NOT resolve node a.mjs b.mjs")
	}
	if !DoesPassResolveFailure(idAB, idAB) {
		t.Fatalf("node a.mjs b.mjs must resolve itself")
	}
}

func TestV1227SelectionKeyAndStrictResolution(t *testing.T) {
	// Cross-language SHA-256 parity with Node v1.22.6 check-identity.js test fixture.
	legacyPytest := ExtractCheckIdentityWithOptions("test", "payment", "pytest -c staging.ini tests/pay.py -k premium", ExtractOptions{LegacyScope: true})
	wantV1226 := "test:pytest:selection:9148f31262db87c1e71bf935e5e339a5c67f11bd17d1473499efaf20b21aaeb9"
	if legacyPytest.CheckKey != wantV1226 {
		t.Fatalf("v1.22.6 pytest selection key mismatch:\n got: %s\nwant: %s", legacyPytest.CheckKey, wantV1226)
	}
	curPytest := ExtractCheckIdentity("test", "payment", "pytest -c staging.ini tests/pay.py -k premium")
	if curPytest.CheckKey == wantV1226 {
		t.Fatalf("v1.22.7 pytest -c staging.ini must produce distinct selection key from v1.22.6")
	}
	if !DoesPassResolveFailure(curPytest, curPytest) {
		t.Fatalf("expected identical pytest command to resolve itself")
	}
	plainPytest := ExtractCheckIdentity("test", "payment", "pytest tests/pay.py -k premium")
	if DoesPassResolveFailure(plainPytest, curPytest) {
		t.Fatalf("plain pytest must NOT resolve -c staging.ini pytest")
	}

	// Pre-upgrade key authentication via CheckResolution & DoesBatchPassResolveMissingFailure.
	preUpgrade := []struct {
		cmd      string
		oldKey   string
		otherCmd string
		retryCmd string
	}{
		{
			"npm run test:API",
			"test:pkg-script:script:test:api",
			"npm run test:api",
			"npm run-script test:API",
		},
		{
			"npx playwright test -c mobile.ts e2e/pay.spec.ts",
			"test:playwright:e2e/pay.spec.ts",
			"npx playwright test e2e/pay.spec.ts",
			"npx playwright test --config=mobile.ts e2e/pay.spec.ts",
		},
		{
			"pytest -c staging.ini tests/pay.py",
			"test:pytest:tests/pay.py",
			"pytest tests/pay.py",
			"pytest -c=staging.ini tests/pay.py",
		},
		{
			"pytest -c staging.ini tests/pay.py -k premium",
			wantV1226,
			"pytest tests/pay.py -k premium",
			"pytest -c staging.ini tests/pay.py -k premium",
		},
		{
			"npx vitest run --environment Custom tests/pay.js",
			"test:vitest:tests/pay.js",
			"npx vitest run --environment custom tests/pay.js",
			"npx vitest run --environment=Custom tests/pay.js",
		},
	}
	for _, tc := range preUpgrade {
		ref := FailureRef{Kind: "test", Name: "payment", Command: tc.cmd, CheckKey: tc.oldKey}
		otherID := ExtractCheckIdentity("test", "payment", tc.otherCmd)
		retryID := ExtractCheckIdentity("test", "payment", tc.retryCmd)
		if CheckResolution([]Identity{otherID}, false)(ref) {
			t.Errorf("%q with oldKey %q must NOT be resolved by %q", tc.cmd, tc.oldKey, tc.otherCmd)
		}
		if !CheckResolution([]Identity{retryID}, false)(ref) {
			t.Errorf("%q with oldKey %q MUST be resolved by %q", tc.cmd, tc.oldKey, tc.retryCmd)
		}
		batch := FailureRef{
			Kind:            "test",
			MissingDetails:  true,
			ScopedBatch:     true,
			BatchTotalCount: 1,
			BatchKeys:       []string{tc.oldKey},
			BatchCommands:   []BatchCommandRef{{Kind: "test", Name: "payment", Command: tc.cmd}},
		}
		if DoesBatchPassResolveMissingFailure([]Identity{otherID}, batch) {
			t.Errorf("batch %q must NOT be resolved by %q", tc.cmd, tc.otherCmd)
		}
		if !DoesBatchPassResolveMissingFailure([]Identity{retryID}, batch) {
			t.Errorf("batch %q MUST be resolved by %q", tc.cmd, tc.retryCmd)
		}
	}

	// Case-sensitive filters & Vitest -t / --testNamePattern aliases.
	vShort := ExtractCheckIdentity("test", "pay", "npx vitest run -t ADMIN tests/pay.test.js")
	vLong := ExtractCheckIdentity("test", "pay", "npx vitest run --testNamePattern=ADMIN tests/pay.test.js")
	vLower := ExtractCheckIdentity("test", "pay", "npx vitest run -t admin tests/pay.test.js")
	if vShort.CheckKey != vLong.CheckKey {
		t.Fatalf("vitest -t and --testNamePattern must share checkKey: %q vs %q", vShort.CheckKey, vLong.CheckKey)
	}
	if vShort.CheckKey == vLower.CheckKey || DoesPassResolveFailure(vLower, vShort) {
		t.Fatalf("case-sensitive vitest filter must stay distinct")
	}

	// Package wrappers & discovery flags.
	for _, tmpl := range []string{
		"npm test -- --test-shard=@/2 a.js b.js",
		"pnpm test --config packages/@/vitest.config.ts",
		"npm test -- --dir packages/@",
		"npm --prefix packages/@ test",
		"pnpm --dir=packages/@ test",
	} {
		id1 := ExtractCheckIdentity("test", "pay", tmpl[:len(tmpl)])
		_ = id1
		var c1, c2 string
		for i := 0; i < len(tmpl); i++ {
			if tmpl[i] == '@' {
				c1 = tmpl[:i] + "1" + tmpl[i+1:]
				c2 = tmpl[:i] + "2" + tmpl[i+1:]
				break
			}
		}
		a := ExtractCheckIdentity("test", "pay", c1)
		b := ExtractCheckIdentity("test", "pay", c2)
		if DoesPassResolveFailure(b, a) {
			t.Errorf("%q must NOT resolve %q", c2, c1)
		}
		if !DoesPassResolveFailure(a, a) {
			t.Errorf("%q must resolve itself", c1)
		}
	}

	// Strict workspace / project / discovery boundary before broad pass.
	for _, tc := range [][2]string{
		{"npm -w packages/api test", "npm test"},
		{"pnpm --filter api test", "pnpm test"},
		{"npm -w api -w web test", "npm -w api test"},
		{"npx vitest run --project api --project web", "npx vitest run --project api"},
		{"cargo test -p api", "cargo test"},
		{"node --test packages/app/tests/pay.test.js", "node --test tests/pay.test.js"},
		{"node --test packages/app/tests/pay.test.js", "node --test pay.test.js"},
		{"pytest app/tests/pay.py::test_user", "pytest tests/pay.py::test_user"},
		{"pytest tests/pay.py::test_ADMIN", "pytest tests/pay.py::test_admin"},
	} {
		failID := ExtractCheckIdentity("test", "check", tc[0])
		passID := ExtractCheckIdentity("test", "check", tc[1])
		if DoesPassResolveFailure(passID, failID) {
			t.Errorf("%q must NOT resolve %q", tc[1], tc[0])
		}
	}

	// Dart/Flutter strict suite scoping.
	for _, tool := range []string{"dart", "flutter"} {
		f := ExtractCheckIdentity("test", "", tool+" test integration_test/payment_test.dart")
		broad := ExtractCheckIdentity("test", "", tool+" test")
		if DoesPassResolveFailure(broad, f) {
			t.Errorf("%s broad test/ must NOT resolve integration_test/", tool)
		}
		if DoesPassResolveFailure(ExtractCheckIdentity("test", "", tool+" test test/a.dart"), ExtractCheckIdentity("test", "", tool+" test integration_test/test/a.dart")) {
			t.Errorf("%s test/a.dart must NOT resolve integration_test/test/a.dart", tool)
		}
		legacy := FailureRef{Kind: "test", Command: tool + " test --name=old", CheckKey: "test:" + tool + ":test"}
		if CheckResolution([]Identity{broad}, false)(legacy) {
			t.Errorf("%s broad must NOT resolve legacy filtered key", tool)
		}
		if !CheckResolution([]Identity{ExtractCheckIdentity("test", "", tool+" test --name=old")}, false)(legacy) {
			t.Errorf("%s exact filter must resolve legacy filtered key", tool)
		}
	}

	// Abs/rel path comparison anchored to directory key.
	tmpRoot := t.TempDir()
	appDir := tmpRoot + "/app"
	otherRoot := tmpRoot + "/other"
	dir := CheckDirectoryKey(appDir, "")
	absFail := ExtractCheckIdentityWithCwd("test", "", `node --test "`+appDir+`/tests/pay.test.js"`, dir)
	relPass := ExtractCheckIdentityWithCwd("test", "", "node --test tests/pay.test.js", dir)
	if !DoesPassResolveFailure(relPass, absFail) {
		t.Errorf("relative pass anchored to same directory must resolve abs fail (rel=%+v abs=%+v)", relPass, absFail)
	}
	otherDir := CheckDirectoryKey(otherRoot, "")
	otherAbs := ExtractCheckIdentityWithCwd("test", "", `node --test "`+otherRoot+`/tests/pay.test.js"`, dir)
	if DoesPassResolveFailure(relPass, otherAbs) || otherDir == dir {
		t.Errorf("relative pass must NOT resolve abs fail outside directory")
	}
}

func TestShardIdentityPreserved(t *testing.T) {
	s1 := ExtractCheckIdentity("test", "shard1", "node --test --test-shard=1/2 a.test.js b.test.js")
	s2 := ExtractCheckIdentity("test", "shard2", "node --test --test-shard=2/2 a.test.js b.test.js")
	if s1.CheckKey == s2.CheckKey {
		t.Fatalf("expected distinct CheckKeys for --test-shard=1/2 vs 2/2, both got %q", s1.CheckKey)
	}
	if DoesPassResolveFailure(s2, s1) {
		t.Fatalf("passing shard 2/2 must NOT resolve failing shard 1/2")
	}
	if !DoesPassResolveFailure(s1, s1) {
		t.Fatalf("passing shard 1/2 must resolve failing shard 1/2")
	}

	g1 := ExtractCheckIdentity("test", "", "vitest run --shard 1/2 a.test.ts")
	g2 := ExtractCheckIdentity("test", "", "vitest run --shard 2/2 a.test.ts")
	if g1.CheckKey == g2.CheckKey || DoesPassResolveFailure(g2, g1) {
		t.Fatalf("expected --shard 1/2 and 2/2 to be distinct, got %q vs %q", g1.CheckKey, g2.CheckKey)
	}
}

func TestFlagParsingAndTrailingEchoSelection(t *testing.T) {
	// pytest narrowing flags
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "pytest --deselect tests/a.py::test_x"), ExtractCheckIdentity("test", "", "pytest")) {
		t.Fatal("pytest --deselect must not resolve broad pytest")
	}
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "pytest --ignore tests/slow"), ExtractCheckIdentity("test", "", "pytest")) {
		t.Fatal("pytest --ignore must not resolve broad pytest")
	}
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "pytest --collect-only"), ExtractCheckIdentity("test", "", "pytest")) {
		t.Fatal("pytest --collect-only must not resolve broad pytest")
	}

	// vitest --run (boolean) and --exclude
	vRun := ExtractCheckIdentity("test", "", "vitest --run src/a.test.ts")
	vSub := ExtractCheckIdentity("test", "", "vitest run src/a.test.ts")
	if vRun.CheckKey != vSub.CheckKey {
		t.Fatalf("vitest --run mismatch: %q vs %q", vRun.CheckKey, vSub.CheckKey)
	}
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "vitest run --exclude src/slow.test.ts"), ExtractCheckIdentity("test", "", "vitest run")) {
		t.Fatal("vitest --exclude must not resolve broad vitest")
	}

	// jest flags
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "jest --testPathPattern foo"), ExtractCheckIdentity("test", "", "jest")) {
		t.Fatal("jest --testPathPattern must not resolve broad jest")
	}
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "jest --testPathIgnorePatterns slow"), ExtractCheckIdentity("test", "", "jest")) {
		t.Fatal("jest --testPathIgnorePatterns must not resolve broad jest")
	}
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "jest --selectProjects api"), ExtractCheckIdentity("test", "", "jest")) {
		t.Fatal("jest --selectProjects must not resolve broad jest")
	}

	// mocha flags
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "mocha --exclude slow.js"), ExtractCheckIdentity("test", "", "mocha")) {
		t.Fatal("mocha --exclude must not resolve broad mocha")
	}
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "mocha --invert --grep foo"), ExtractCheckIdentity("test", "", "mocha")) {
		t.Fatal("mocha --invert must not resolve broad mocha")
	}

	// go test ignored runtime flags (-count, -timeout, -p) and narrowing -tags
	goBase := ExtractCheckIdentity("test", "", "go test ./pkg/a")
	for _, cmd := range []string{
		"go test -count 1 ./pkg/a",
		"go test -count=1 ./pkg/a",
		"go test -timeout 30s ./pkg/a",
		"go test -p 4 ./pkg/a",
	} {
		if got := ExtractCheckIdentity("test", "", cmd); got.CheckKey != goBase.CheckKey {
			t.Fatalf("%q got %q (paths=%v sel=%v), want %q", cmd, got.CheckKey, got.PathTargets, got.ScopeSelectors, goBase.CheckKey)
		}
	}
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "go test -tags integration ./pkg/a"), goBase) {
		t.Fatal("go test -tags must not resolve untagged go test")
	}

	// cargo test --features and --workspace --
	if DoesPassResolveFailure(ExtractCheckIdentity("test", "", "cargo test --features extra"), ExtractCheckIdentity("test", "", "cargo test")) {
		t.Fatal("cargo test --features must not resolve broad cargo test")
	}
	cargoWs := ExtractCheckIdentity("test", "", "cargo test --workspace -- my_test")
	if len(cargoWs.ScopeSelectors) != 0 || len(cargoWs.Filters) == 0 {
		t.Fatalf("cargo test --workspace -- my_test misparsed: sel=%v filters=%v", cargoWs.ScopeSelectors, cargoWs.Filters)
	}

	// Trailing echo done must not collapse distinct go test clauses.
	eA := ExtractCheckIdentity("test", "", "go test ./pkg/a && echo done")
	eB := ExtractCheckIdentity("test", "", "go test ./pkg/b && echo done")
	if eA.CheckKey == eB.CheckKey || eA.CheckKey != "test:go-test:pkg/a" || eB.CheckKey != "test:go-test:pkg/b" {
		t.Fatalf("trailing echo collision: a=%q b=%q", eA.CheckKey, eB.CheckKey)
	}
}

func TestGoDoubleDashFlagsStayNarrowAndVitestRunStaysBroad(t *testing.T) {
	broadGo := ExtractCheckIdentity("test", "", "go test ./...")
	narrowFail := ExtractCheckIdentity("test", "", "go test -run=TestBad ./...")
	if !broadGo.IsBroad {
		t.Fatalf("expected go test ./... to be broad, got %+v", broadGo)
	}

	narrowCmds := []string{
		"go test --run=TestOther ./...",
		"go test --run TestOther .",
		"go test --tags=unit ./...",
		"go test --tags unit ./...",
		"go test --short ./...",
	}
	for _, cmd := range narrowCmds {
		id := ExtractCheckIdentity("test", "", cmd)
		if id.IsBroad {
			t.Fatalf("expected %q to stay narrow (IsBroad=false), got %+v", cmd, id)
		}
		if DoesPassResolveFailure(id, broadGo) {
			t.Fatalf("narrow pass %q must NOT resolve broad failure %q", cmd, "go test ./...")
		}
		if DoesPassResolveFailure(id, narrowFail) {
			t.Fatalf("narrow pass %q must NOT resolve distinct failure %q", cmd, "go test -run=TestBad ./...")
		}
	}

	vitestRun := ExtractCheckIdentity("test", "", "vitest --run")
	if !vitestRun.IsBroad {
		t.Fatalf("expected vitest --run to stay broad (IsBroad=true), got %+v", vitestRun)
	}
}
