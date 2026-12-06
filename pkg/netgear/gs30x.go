package netgear

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// GS30x series (GS305EP/EPP, GS308EP/EPP) PoE support. The request formats
// are the ones the switch's own web UI posts to PoEPortConfig.cgi, and the
// parsers were written against pages captured from a GS308EPP; see
// testdata/gs308epp.

const (
	gs30xPoEStatusPath = "/getPoePortStatus.cgi"
	gs30xPoEConfigPath = "/PoEPortConfig.cgi"

	gs30xReplySuccess = "SUCCESS"

	// The status page labels each reading with a localisation key instead of
	// text, and the values carry no units.
	gs30xLabelVoltage     = "ml570"
	gs30xLabelCurrent     = "ml572"
	gs30xLabelPower       = "ml574"
	gs30xLabelTemperature = "ml575"
	gs30xLabelError       = "ml581"

	gs30xAdminEnabled       = "1"
	gs30xLongerDetectEnable = "3"
)

var (
	gs30xPowerModes = map[string]POEMode{
		"0": POEMode8023af,
		"1": POEModeLegacy,
		"2": POEModePre8023at,
		"3": POEMode8023at,
	}
	gs30xPriorities = map[string]POEPriority{
		"0": POEPriorityLow,
		"2": POEPriorityHigh,
		"3": POEPriorityCritical,
	}
	gs30xLimitTypes = map[string]POELimitType{
		"0": POELimitTypeNone,
		"1": POELimitTypeClass,
		"2": POELimitTypeUser,
	}
	gs30xDetectionTypes = map[string]string{
		"1": "Legacy",
		"2": "IEEE 802",
		"3": "4pt 802.3af + Legacy",
	}
)

// gs30xPortConfig is one port's settings as the raw codes the config page
// carries in hidden inputs. An update posts every field back, so the fields
// it does not change keep the switch's own values.
type gs30xPortConfig struct {
	portID       int
	portName     string
	adminMode    string
	powerMode    string
	priority     string
	limitType    string
	powerLimit   string
	detection    string
	longerDetect string
}

type gs30xConfigPage struct {
	hash  string
	ports []gs30xPortConfig
}

func (m *POEManager) getStatusGS30x(ctx context.Context) ([]POEPortStatus, error) {
	response, err := m.client.makeAuthenticatedRequest(ctx, "GET", gs30xPoEStatusPath, nil)
	if err != nil {
		return nil, NewOperationError("failed to get POE status", err)
	}
	statuses, err := parseGS30xPOEStatus(response)
	if err != nil {
		return nil, NewParsingError("failed to parse POE status", err)
	}
	return statuses, nil
}

func (m *POEManager) getSettingsGS30x(ctx context.Context) ([]POEPortSettings, error) {
	page, err := m.getConfigPageGS30x(ctx)
	if err != nil {
		return nil, err
	}
	settings := make([]POEPortSettings, 0, len(page.ports))
	for _, port := range page.ports {
		setting, err := port.settings()
		if err != nil {
			return nil, NewParsingError("failed to parse POE settings", err)
		}
		settings = append(settings, setting)
	}
	return settings, nil
}

func (m *POEManager) getConfigPageGS30x(ctx context.Context) (*gs30xConfigPage, error) {
	response, err := m.client.makeAuthenticatedRequest(ctx, "GET", gs30xPoEConfigPath, nil)
	if err != nil {
		return nil, NewOperationError("failed to get POE settings", err)
	}
	page, err := parseGS30xConfigPage(response)
	if err != nil {
		return nil, NewParsingError("failed to parse POE settings", err)
	}
	return page, nil
}

// updatePortsGS30x validates every update before sending any, so a bad entry
// cannot leave the batch half applied.
func (m *POEManager) updatePortsGS30x(ctx context.Context, updates []POEPortUpdate) error {
	for _, update := range updates {
		if update.Mode != nil || update.Priority != nil || update.PowerLimitType != nil ||
			update.PowerLimitW != nil || update.DetectionType != nil {
			return NewOperationError(fmt.Sprintf("port %d: only Enabled can be changed on GS30x switches", update.PortID), nil)
		}
		if update.Enabled == nil {
			return NewOperationError(fmt.Sprintf("port %d: update changes nothing", update.PortID), nil)
		}
	}

	page, err := m.getConfigPageGS30x(ctx)
	if err != nil {
		return err
	}
	for _, update := range updates {
		if err := page.validatePort(update.PortID); err != nil {
			return err
		}
	}

	for _, update := range updates {
		port := page.ports[update.PortID-1]
		adminMode := "0"
		if *update.Enabled {
			adminMode = gs30xAdminEnabled
		}
		form := url.Values{
			"hash":           {page.hash},
			"ACTION":         {"Apply"},
			"portID":         {strconv.Itoa(update.PortID - 1)},
			"ADMIN_MODE":     {adminMode},
			"PORT_PRIO":      {port.priority},
			"POW_MOD":        {port.powerMode},
			"POW_LIMT_TYP":   {port.limitType},
			"POW_LIMT":       {port.powerLimit},
			"DETEC_TYP":      {port.detection},
			"DISCONNECT_TYP": {port.longerDetect},
		}
		response, err := m.client.makeAuthenticatedRequest(ctx, "POST", gs30xPoEConfigPath, form)
		if err != nil {
			return NewOperationError(fmt.Sprintf("failed to update port %d", update.PortID), err)
		}
		if err := checkGS30xReply(response); err != nil {
			return NewOperationError(fmt.Sprintf("update failed for port %d", update.PortID), err)
		}
	}
	return nil
}

func (m *POEManager) cyclePowerGS30x(ctx context.Context, portIDs []int) error {
	page, err := m.getConfigPageGS30x(ctx)
	if err != nil {
		return err
	}
	form := url.Values{"hash": {page.hash}, "ACTION": {"Reset"}}
	for _, portID := range portIDs {
		if err := page.validatePort(portID); err != nil {
			return err
		}
		form.Set(fmt.Sprintf("port%d", portID-1), "checked")
	}
	response, err := m.client.makeAuthenticatedRequest(ctx, "POST", gs30xPoEConfigPath, form)
	if err != nil {
		return NewOperationError(fmt.Sprintf("failed to cycle power for ports %v", portIDs), err)
	}
	if err := checkGS30xReply(response); err != nil {
		return NewOperationError(fmt.Sprintf("power cycle failed for ports %v", portIDs), err)
	}
	return nil
}

func (p *gs30xConfigPage) validatePort(portID int) error {
	if portID < 1 || portID > len(p.ports) {
		return NewOperationError(fmt.Sprintf("port %d is outside the PoE ports 1..%d", portID, len(p.ports)), nil)
	}
	return nil
}

func checkGS30xReply(response string) error {
	reply := strings.TrimSpace(response)
	if reply == gs30xReplySuccess {
		return nil
	}
	if len(reply) > replyExcerptLength {
		reply = reply[:replyExcerptLength] + "..."
	}
	return fmt.Errorf("switch replied %q", reply)
}

func parseGS30xPOEStatus(content string) ([]POEPortStatus, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("parse HTML: %w", err)
	}
	var statuses []POEPortStatus
	var parseErr error
	doc.Find("li.poePortStatusListItem").EachWithBreak(func(_ int, port *goquery.Selection) bool {
		status, err := parseGS30xPortStatus(port)
		if err != nil {
			parseErr = err
			return false
		}
		statuses = append(statuses, status)
		return true
	})
	if parseErr != nil {
		return nil, parseErr
	}
	if len(statuses) == 0 {
		return nil, fmt.Errorf("no PoE ports found in status page")
	}
	return statuses, nil
}

func parseGS30xPortStatus(port *goquery.Selection) (POEPortStatus, error) {
	portID, err := parseGS30xPortID(port)
	if err != nil {
		return POEPortStatus{}, err
	}
	status := POEPortStatus{
		PortID:     portID,
		Status:     fieldText(port, "span.poe-power-mode span"),
		PowerClass: parseGS30xPowerClass(fieldText(port, "span.poe-portPwr-width span")),
	}
	numbers := map[string]*float64{
		gs30xLabelVoltage:     &status.VoltageV,
		gs30xLabelCurrent:     &status.CurrentMA,
		gs30xLabelPower:       &status.PowerW,
		gs30xLabelTemperature: &status.TemperatureC,
	}
	var parseErr error
	port.Find("div.poe_port_status div.hid_info_cell").EachWithBreak(func(_ int, cell *goquery.Selection) bool {
		label := fieldText(cell, "div.hid_info_title span")
		value := strings.TrimSpace(cell.Children().Not("div.hid_info_title").Find("span").First().Text())
		if label == gs30xLabelError {
			status.ErrorStatus = value
			return true
		}
		target, ok := numbers[label]
		if !ok {
			return true
		}
		number, err := strconv.ParseFloat(value, 64)
		if err != nil {
			parseErr = fmt.Errorf("port %d: %s value %q is not a number", portID, label, value)
			return false
		}
		*target = number
		return true
	})
	return status, parseErr
}

// parseGS30xPowerClass turns the localisation key "ml003@4@" into "4"; a
// port with nothing detected shows plain text such as "Unknown".
func parseGS30xPowerClass(text string) string {
	if strings.HasPrefix(text, "ml") {
		if _, class, found := strings.Cut(text, "@"); found {
			return strings.TrimSuffix(class, "@")
		}
	}
	return text
}

func parseGS30xPortID(port *goquery.Selection) (int, error) {
	value, _ := port.Find("input[type=hidden].port").First().Attr("value")
	portID, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("port number %q: %w", value, err)
	}
	return portID, nil
}

func parseGS30xConfigPage(content string) (*gs30xConfigPage, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("parse HTML: %w", err)
	}
	page := &gs30xConfigPage{}
	page.hash, _ = doc.Find("input#hash").First().Attr("value")
	if page.hash == "" {
		return nil, fmt.Errorf("no security hash in settings page")
	}
	var parseErr error
	doc.Find("li.poePortSettingListItem").EachWithBreak(func(index int, item *goquery.Selection) bool {
		portID, err := parseGS30xPortID(item)
		if err != nil {
			parseErr = err
			return false
		}
		// Updates address ports by position, so the page must list them in order.
		if portID != index+1 {
			parseErr = fmt.Errorf("settings entry %d is port %d", index+1, portID)
			return false
		}
		page.ports = append(page.ports, gs30xPortConfig{
			portID:       portID,
			portName:     hiddenValue(item, "input.portName"),
			adminMode:    hiddenValue(item, "input#hidPortPwr"),
			powerMode:    hiddenValue(item, "input#hidPwrMode"),
			priority:     hiddenValue(item, "input#hidPortPrio"),
			limitType:    hiddenValue(item, "input#hidLimitType"),
			powerLimit:   hiddenValue(item, "input.pwrLimit"),
			detection:    hiddenValue(item, "input#hidDetecType"),
			longerDetect: hiddenValue(item, "input.longerDetect"),
		})
		return true
	})
	if parseErr != nil {
		return nil, parseErr
	}
	if len(page.ports) == 0 {
		return nil, fmt.Errorf("no PoE ports found in settings page")
	}
	return page, nil
}

func (c gs30xPortConfig) settings() (POEPortSettings, error) {
	setting := POEPortSettings{
		PortID:              c.portID,
		PortName:            c.portName,
		Enabled:             c.adminMode == gs30xAdminEnabled,
		Mode:                gs30xPowerModes[c.powerMode],
		Priority:            gs30xPriorities[c.priority],
		PowerLimitType:      gs30xLimitTypes[c.limitType],
		DetectionType:       gs30xDetectionTypes[c.detection],
		LongerDetectionTime: c.longerDetect == gs30xLongerDetectEnable,
	}
	if c.powerLimit != "" {
		limit, err := strconv.ParseFloat(c.powerLimit, 64)
		if err != nil {
			return POEPortSettings{}, fmt.Errorf("port %d: power limit %q is not a number", c.portID, c.powerLimit)
		}
		setting.PowerLimitW = limit
	}
	return setting, nil
}

func hiddenValue(item *goquery.Selection, selector string) string {
	value, _ := item.Find(selector).First().Attr("value")
	return strings.TrimSpace(value)
}
