package store_test

import (
	"context"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"avari-control-plane/internal/store"
	"avari-control-plane/internal/store/sqlite"
)

type roleDef struct {
	name string
	typ  reflect.Type
}

func interfaceType[T any]() reflect.Type {
	return reflect.TypeOf((*T)(nil)).Elem()
}

func storeRoles() []roleDef {
	return []roleDef{
		{"LifecycleStore", interfaceType[store.LifecycleStore]()},
		{"UserStore", interfaceType[store.UserStore]()},
		{"RegistrationStore", interfaceType[store.RegistrationStore]()},
		{"PasskeyStore", interfaceType[store.PasskeyStore]()},
		{"SessionStore", interfaceType[store.SessionStore]()},
		{"AuthCodeStore", interfaceType[store.AuthCodeStore]()},
		{"RecoveryStore", interfaceType[store.RecoveryStore]()},
		{"StepUpStore", interfaceType[store.StepUpStore]()},
		{"AdminNotificationStore", interfaceType[store.AdminNotificationStore]()},
		{"AvailabilityStore", interfaceType[store.AvailabilityStore]()},
		{"TelegramBotLoginStore", interfaceType[store.TelegramBotLoginStore]()},
		{"NodeStore", interfaceType[store.NodeStore]()},
		{"DiagnosticsStore", interfaceType[store.DiagnosticsStore]()},
		{"HealthMatrixStore", interfaceType[store.HealthMatrixStore]()},
		{"ProfileStore", interfaceType[store.ProfileStore]()},
		{"CredentialStore", interfaceType[store.CredentialStore]()},
		{"OperationStore", interfaceType[store.OperationStore]()},
		{"IdempotencyStore", interfaceType[store.IdempotencyStore]()},
		{"AuditStore", interfaceType[store.AuditStore]()},
		{"CascadeStore", interfaceType[store.CascadeStore]()},
		{"BillingStore", interfaceType[store.BillingStore]()},
		{"UsageStore", interfaceType[store.UsageStore]()},
		{"SettingsStore", interfaceType[store.SettingsStore]()},
		{"MCPStore", interfaceType[store.MCPStore]()},
		{"AccessGroupStore", interfaceType[store.AccessGroupStore]()},
	}
}

func interfaceMethods(t reflect.Type) map[string]bool {
	out := map[string]bool{}
	for i := 0; i < t.NumMethod(); i++ {
		out[t.Method(i).Name] = true
	}
	return out
}

func roleCoverageIssues(composite reflect.Type, roles []roleDef) []string {
	var issues []string
	if composite.Kind() != reflect.Interface {
		return []string{"composite is not an interface"}
	}
	compositeMethods := interfaceMethods(composite)
	owners := map[string]string{}
	union := map[string]bool{}
	for _, role := range roles {
		if role.typ.Kind() != reflect.Interface {
			issues = append(issues, role.name+" is not an interface")
			continue
		}
		methods := interfaceMethods(role.typ)
		if len(methods) == 0 {
			issues = append(issues, role.name+" has no methods")
		}
		names := make([]string, 0, len(methods))
		for name := range methods {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if prev, exists := owners[name]; exists {
				issues = append(issues, name+" duplicated in "+prev+" and "+role.name)
			} else {
				owners[name] = role.name
			}
			union[name] = true
			if !compositeMethods[name] {
				issues = append(issues, role.name+"."+name+" is not in composite Store")
			}
		}
	}
	for name := range compositeMethods {
		if !union[name] {
			issues = append(issues, "composite Store."+name+" is not covered by any role")
		}
	}
	sort.Strings(issues)
	return issues
}

func TestStoreRolesPartitionComposite(t *testing.T) {
	composite := interfaceType[store.Store]()
	roles := storeRoles()
	if issues := roleCoverageIssues(composite, roles); len(issues) != 0 {
		t.Fatalf("store roles do not partition composite Store: %v", issues)
	}
	if len(roles) < 15 {
		t.Fatalf("expected granular role interfaces, got %d", len(roles))
	}
	compositeCount := composite.NumMethod()
	for _, role := range roles {
		if role.typ.NumMethod() >= compositeCount {
			t.Fatalf("%s has %d methods, not narrower than composite Store (%d)", role.name, role.typ.NumMethod(), compositeCount)
		}
	}
	byName := map[string]reflect.Type{}
	for _, role := range roles {
		byName[role.name] = role.typ
	}
	for _, name := range []string{
		"UserStore", "RegistrationStore", "ProfileStore", "NodeStore",
		"AvailabilityStore", "OperationStore", "BillingStore", "UsageStore",
		"DiagnosticsStore", "MCPStore", "AuditStore", "SessionStore", "StepUpStore",
	} {
		if _, ok := byName[name]; !ok {
			t.Fatalf("missing role interface %s", name)
		}
	}
}

type syntheticComposite interface {
	A()
	B()
	D()
}

type syntheticRoleA interface {
	A()
}

type syntheticRoleB interface {
	B()
}

type syntheticRoleBDuplicate interface {
	B()
}

type syntheticRoleExtra interface {
	C()
}

func TestRoleCoverageCheckerRejectsMissingDuplicateAndExtraMethods(t *testing.T) {
	composite := interfaceType[syntheticComposite]()
	issues := roleCoverageIssues(composite, []roleDef{
		{"A", interfaceType[syntheticRoleA]()},
		{"BDup1", interfaceType[syntheticRoleB]()},
		{"BDup2", interfaceType[syntheticRoleBDuplicate]()},
		{"Extra", interfaceType[syntheticRoleExtra]()},
	})
	joined := strings.Join(issues, "\n")
	for _, want := range []string{
		"B duplicated",
		"composite Store.D is not covered",
		"C is not in composite Store",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("issues %v do not contain %q", issues, want)
		}
	}
}

func TestStoreRolesCompileAgainstSQLiteAndRejectPartialImplementation(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "roles.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dbType := reflect.TypeOf(db)
	var composite store.Store = db
	if composite == nil {
		t.Fatal("sqlite DB does not implement composite Store")
	}
	for _, role := range storeRoles() {
		if !dbType.Implements(role.typ) {
			t.Fatalf("sqlite DB does not implement %s", role.name)
		}
	}

	var partial partialUserStore
	if reflect.TypeOf(partial).Implements(interfaceType[store.UserStore]()) {
		t.Fatal("partial user store unexpectedly implements UserStore")
	}
	if reflect.TypeOf(partial).Implements(interfaceType[store.Store]()) {
		t.Fatal("partial user store unexpectedly implements composite Store")
	}

	withTx, ok := interfaceType[store.Store]().MethodByName("WithTx")
	if !ok {
		t.Fatal("store.Store must retain WithTx")
	}
	if !strings.Contains(withTx.Type.String(), "func(context.Context, func(store.Store) error) error") {
		t.Fatalf("WithTx signature changed: %s", withTx.Type.String())
	}
}

type partialUserStore struct{}

func (partialUserStore) GetUserByID(context.Context, string) (*store.User, error) {
	return nil, store.ErrNotFound
}
