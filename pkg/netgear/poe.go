package netgear

import (
	"context"
	"fmt"

	"github.com/gherlein/go-netgear/pkg/netgear/internal"
)

// POEManager handles POE-related operations
type POEManager struct {
	client *Client
	parser *internal.POEDataParser
}

// newPOEManager creates a new POE manager (internal constructor)
func newPOEManager(client *Client) *POEManager {
	return &POEManager{
		client: client,
		parser: internal.NewPOEDataParser(),
	}
}

// GetStatus retrieves POE status for all ports
func (m *POEManager) GetStatus(ctx context.Context) ([]POEPortStatus, error) {
	if !m.client.IsAuthenticated() {
		return nil, ErrNotAuthenticated
	}
	switch {
	case m.client.model.IsModel30x():
		return m.getStatusGS30x(ctx)
	case m.client.model.IsModel316():
		return m.getStatusGS316(ctx)
	}
	return nil, NewOperationError("POE status not supported for this model", nil)
}

// GetSettings retrieves POE settings for all ports
func (m *POEManager) GetSettings(ctx context.Context) ([]POEPortSettings, error) {
	if !m.client.IsAuthenticated() {
		return nil, ErrNotAuthenticated
	}
	switch {
	case m.client.model.IsModel30x():
		return m.getSettingsGS30x(ctx)
	case m.client.model.IsModel316():
		return m.getSettingsGS316(ctx)
	}
	return nil, NewOperationError("POE settings not supported for this model", nil)
}

// UpdatePort updates settings for specific ports
func (m *POEManager) UpdatePort(ctx context.Context, updates ...POEPortUpdate) error {
	if !m.client.IsAuthenticated() {
		return ErrNotAuthenticated
	}
	if len(updates) == 0 {
		return NewOperationError("no updates provided", nil)
	}
	switch {
	case m.client.model.IsModel30x():
		return m.updatePortsGS30x(ctx, updates)
	case m.client.model.IsModel316():
		return m.updatePortsGS316(ctx, updates)
	}
	return NewOperationError("POE updates not supported for this model", nil)
}

// CyclePower performs a power cycle on specified ports
func (m *POEManager) CyclePower(ctx context.Context, portIDs ...int) error {
	if !m.client.IsAuthenticated() {
		return ErrNotAuthenticated
	}
	if len(portIDs) == 0 {
		return NewOperationError("no ports specified for power cycle", nil)
	}
	switch {
	case m.client.model.IsModel30x():
		return m.cyclePowerGS30x(ctx, portIDs)
	case m.client.model.IsModel316():
		return m.cyclePowerGS316(ctx, portIDs)
	}
	return NewOperationError("POE power cycle not supported for this model", nil)
}

// EnablePort enables POE on the specified port
func (m *POEManager) EnablePort(ctx context.Context, portID int) error {
	enabled := true
	return m.UpdatePort(ctx, POEPortUpdate{
		PortID:  portID,
		Enabled: &enabled,
	})
}

// DisablePort disables POE on the specified port
func (m *POEManager) DisablePort(ctx context.Context, portID int) error {
	enabled := false
	return m.UpdatePort(ctx, POEPortUpdate{
		PortID:  portID,
		Enabled: &enabled,
	})
}

// SetPortMode sets the POE mode for a specific port
func (m *POEManager) SetPortMode(ctx context.Context, portID int, mode POEMode) error {
	return m.UpdatePort(ctx, POEPortUpdate{
		PortID: portID,
		Mode:   &mode,
	})
}

// SetPortPriority sets the POE priority for a specific port
func (m *POEManager) SetPortPriority(ctx context.Context, portID int, priority POEPriority) error {
	return m.UpdatePort(ctx, POEPortUpdate{
		PortID:   portID,
		Priority: &priority,
	})
}

// SetPortPowerLimit sets the power limit for a specific port
func (m *POEManager) SetPortPowerLimit(ctx context.Context, portID int, limitType POELimitType, limitW float64) error {
	return m.UpdatePort(ctx, POEPortUpdate{
		PortID:         portID,
		PowerLimitType: &limitType,
		PowerLimitW:    &limitW,
	})
}

// GetPortStatus gets the POE status for a specific port
func (m *POEManager) GetPortStatus(ctx context.Context, portID int) (*POEPortStatus, error) {
	statuses, err := m.GetStatus(ctx)
	if err != nil {
		return nil, err
	}

	for _, status := range statuses {
		if status.PortID == portID {
			return &status, nil
		}
	}

	return nil, NewOperationError(fmt.Sprintf("port %d not found", portID), nil)
}

// GetPortSettings gets the POE settings for a specific port
func (m *POEManager) GetPortSettings(ctx context.Context, portID int) (*POEPortSettings, error) {
	settings, err := m.GetSettings(ctx)
	if err != nil {
		return nil, err
	}

	for _, setting := range settings {
		if setting.PortID == portID {
			return &setting, nil
		}
	}

	return nil, NewOperationError(fmt.Sprintf("port %d not found", portID), nil)
}