package service

import (
	"errors"
	"testing"
)

type startupRecoveryVlessCtrl struct {
	*mockVlessCtrl
	called bool
	err    error
}

func (c *startupRecoveryVlessCtrl) CheckStartupRecovery() error {
	c.called = true
	return c.err
}

func TestAdminCheckVlessStartupRecoveryUsesInterface(t *testing.T) {
	svc, _, _ := setupTestAdmin(t)
	ctrl := &startupRecoveryVlessCtrl{mockVlessCtrl: &mockVlessCtrl{}}
	svc.SetVlessController(ctrl)
	if err := svc.CheckVlessStartupRecovery(); err != nil || !ctrl.called {
		t.Fatalf("CheckVlessStartupRecovery called=%v err=%v", ctrl.called, err)
	}
	ctrl.called = false
	sentinel := errors.New("ambiguous recovery")
	ctrl.err = sentinel
	if err := svc.CheckVlessStartupRecovery(); !errors.Is(err, sentinel) || !ctrl.called {
		t.Fatalf("CheckVlessStartupRecovery error=%v called=%v", err, ctrl.called)
	}
}
