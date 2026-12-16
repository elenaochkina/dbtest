package console

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/elenaochkina/dbtest/internal/console/form"
	"github.com/elenaochkina/dbtest/internal/logbus"
	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/cloud"
)

type model struct {
	width         int
	height        int
	services      []serviceStatus
	events        <-chan service.Event
	retry         func()
	startWorkflow func(service.Workflow) (string, error)
	cursor        int
	form          form.Form
	log           []logbus.Line
	collectLogs   func() []logbus.Line
	clouds        []cloudStatus
	checkCloud    func(context.Context, provider.CloudName) provider.Status
}

// New returns the console model, showing the service launcher's services and
// the lines logged to logs.
func New(serviceLauncher *service.Launcher, logs *logbus.Bus) tea.Model {
	var clouds []cloudStatus
	for _, name := range cloud.Names() {
		clouds = append(clouds, cloudStatus{name: name})
	}
	return model{
		services: []serviceStatus{
			{name: "state db", state: service.StateStarting},
			{name: "temporal", state: service.StateStarting},
			{name: "telemetry", state: service.StateStarting},
			{name: "worker", state: service.StateStarting},
			{name: "grafana", state: service.StateStarting},
			{name: "prometheus", state: service.StateStarting},
		},
		events:        serviceLauncher.Events(),
		retry:         serviceLauncher.RetryFailed,
		startWorkflow: serviceLauncher.StartWorkflow,
		collectLogs:   logs.Collect,
		clouds:        clouds,
		checkCloud:    checkCloud,
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(waitForEvent(m.events), collectLogs(m.collectLogs), checkClouds(m.clouds, m.checkCloud))
}

func (m model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		m.width = message.Width
		m.height = message.Height
	case service.Event:
		m.setServiceState(message)
		return m, waitForEvent(m.events)
	case logBatchMsg:
		m.appendLog(message)
		return m, collectLogs(m.collectLogs)
	case cloudStatusMsg:
		m.setCloudStatus(message)
	case tea.KeyPressMsg:
		return m.handleKey(message)
	}
	return m, nil
}
