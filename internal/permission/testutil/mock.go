package testutil

import (
	"context"

	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/pubsub"
)

// MockPermissionService implements permission.Service for testing. It always
// approves requests and reports the plain behaviour.
type MockPermissionService struct {
	*pubsub.Broker[permission.PermissionRequest]
}

func (m *MockPermissionService) Request(ctx context.Context, req permission.CreatePermissionRequest) (bool, error) {
	return true, nil
}

func (m *MockPermissionService) Grant(req permission.PermissionRequest) bool { return true }

func (m *MockPermissionService) Deny(req permission.PermissionRequest) bool { return true }

func (m *MockPermissionService) GrantPersistent(req permission.PermissionRequest) bool {
	return true
}


func (m *MockPermissionService) SetMode(mode permission.Mode) {}

func (m *MockPermissionService) GetMode() permission.Mode { return "" }

func (m *MockPermissionService) SetSessionMode(sessionID string, mode permission.Mode) {}

func (m *MockPermissionService) SessionMode(sessionID string) permission.Mode {
	return ""
}

func (m *MockPermissionService) SubscribeNotifications(ctx context.Context) <-chan pubsub.Event[permission.PermissionNotification] {
	return make(<-chan pubsub.Event[permission.PermissionNotification])
}

func (m *MockPermissionService) SubscribeModeChanges(ctx context.Context) <-chan pubsub.Event[permission.ModeChangedEvent] {
	return make(<-chan pubsub.Event[permission.ModeChangedEvent])
}

func (m *MockPermissionService) ActiveRequests() []permission.PermissionRequest {
	return nil
}

func (m *MockPermissionService) SetSessionScope(scope permission.SessionScope) {}
