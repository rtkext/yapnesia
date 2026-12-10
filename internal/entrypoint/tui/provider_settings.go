package tui

import (
	"context"

	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
)

type providerSettings interface {
	Startup() entity.ProviderStartupSettings
	Load(context.Context) (entity.ProviderSettings, error)
	Save(context.Context, entity.SessionSource, entity.ProviderPaths) (entity.ProviderPaths, error)
	Inspect(context.Context, entity.SessionSource, entity.ProviderPaths) entity.ProviderInstallation
}

type providerSettingsState struct {
	useCase         providerSettings
	saved           entity.ProviderSettings
	installations   map[entity.SessionSource]entity.ProviderInstallation
	ready, saving   bool
	restartRequired bool
	err             error
	readID          uint64
	readCtx         context.Context
	cancelRead      context.CancelFunc
}

type providerSettingsLoaded struct {
	id    uint64
	paths entity.ProviderSettings
	err   error
}

type providerInspected struct {
	id           uint64
	source       entity.SessionSource
	paths        entity.ProviderPaths
	installation entity.ProviderInstallation
}

type providerSettingsSaved struct {
	source entity.SessionSource
	paths  entity.ProviderPaths
	err    error
}

func (p *providerSettingsState) stopRead() {
	if p.cancelRead != nil {
		p.cancelRead()
		p.cancelRead = nil
	}
}

func (m *model) loadProviderSettings() tea.Cmd {
	p := &m.providers
	if p.useCase == nil {
		return nil
	}
	p.stopRead()
	p.readCtx, p.cancelRead = context.WithCancel(m.ctx)
	p.readID++
	p.ready, p.err = false, nil
	p.installations = make(map[entity.SessionSource]entity.ProviderInstallation)
	ctx, id, service := p.readCtx, p.readID, p.useCase
	return func() tea.Msg {
		paths, err := service.Load(ctx)
		return providerSettingsLoaded{id: id, paths: paths, err: err}
	}
}

func (m *model) acceptProviderSettings(msg providerSettingsLoaded) tea.Cmd {
	p := &m.providers
	if p.cancelRead == nil || msg.id != p.readID {
		return nil
	}
	if msg.err != nil {
		p.err = msg.err
		return nil
	}
	p.saved = msg.paths
	if p.saved == nil {
		p.saved = make(entity.ProviderSettings)
	}
	p.ready = true
	m.updateRestartRequired()
	var checks []tea.Cmd
	for _, source := range m.sessionSources {
		if source.HasProviderSettings() {
			checks = append(checks, m.checkProvider(source))
		}
	}
	return tea.Batch(checks...)
}

func (m *model) checkProvider(source entity.SessionSource) tea.Cmd {
	p := &m.providers
	ctx, id, service, paths := p.readCtx, p.readID, p.useCase, p.saved[source]
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		return providerInspected{id: id, source: source, paths: paths, installation: service.Inspect(ctx, source, paths)}
	}
}

func (p *providerSettingsState) acceptInspection(msg providerInspected) {
	if p.cancelRead != nil && msg.id == p.readID && p.saved[msg.source] == msg.paths {
		p.installations[msg.source] = msg.installation
	}
}

func (m *model) saveProviderSetting(row settingsRow, value string) tea.Cmd {
	p := &m.providers
	paths := p.saved[row.source]
	if row.kind == settingBinary {
		paths.Binary = value
	} else {
		paths.SessionsPath = value
	}
	p.saving = true
	ctx, service, source := m.ctx, p.useCase, row.source
	return func() tea.Msg {
		paths, err := service.Save(ctx, source, paths)
		return providerSettingsSaved{source: source, paths: paths, err: err}
	}
}

func (m *model) acceptProviderSave(msg providerSettingsSaved) tea.Cmd {
	p := &m.providers
	p.saving = false
	if msg.err != nil {
		m.settings.editErr = msg.err
		return nil
	}
	p.saved[msg.source] = msg.paths
	m.updateRestartRequired()
	delete(p.installations, msg.source)
	m.closeSettingsEditor()
	return m.checkProvider(msg.source)
}

func (m *model) updateRestartRequired() {
	p := &m.providers
	startup := p.useCase.Startup()
	p.restartRequired = startup.Err != nil
	for _, source := range m.sessionSources {
		if p.saved[source] != startup.Paths[source] {
			p.restartRequired = true
			break
		}
	}
}
