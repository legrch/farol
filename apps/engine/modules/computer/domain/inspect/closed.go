// Package inspect reads the Task route from offline settings.
package inspect

import (
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

var errPendingEdit = errors.New("offline settings have a pending edit")

// InspectOffline projects the Task route expiry from a trusted settings file.
// A nil expiry means a valid document has no Task route.
func InspectOffline(raw []byte) (*int64, error) {
	return inspectOffline(raw, nil)
}

// InspectOfflineFor requires the settings to belong to the specified computer.
func InspectOfflineFor(raw []byte, computerID string) (*int64, error) {
	return inspectOffline(raw, &computerID)
}

func inspectOffline(raw []byte, computerID *string) (*int64, error) {
	if len(raw) == 0 || len(raw) > 256*1024 || !utf8.Valid(raw) {
		return nil, document.ErrShape
	}
	settings, err := document.Read(raw)
	if err != nil {
		return nil, err
	}
	if computerID != nil && (*computerID == "" || settings.Text("computer.computerId") != *computerID) {
		return nil, document.ErrShape
	}
	if settings.Get("computer.pendingEdit") != nil {
		return nil, errPendingEdit
	}
	route := settings.At("nativeHosts.taskRoute")
	if route == nil {
		return nil, nil
	}
	expiry, ok := route.Get("expiresAt").(float64)
	if !ok || expiry <= 0 || expiry > 9007199254740991 || expiry != float64(int64(expiry)) {
		return nil, document.ErrShape
	}
	value := int64(expiry)
	return &value, nil
}
