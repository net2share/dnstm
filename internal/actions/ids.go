package actions

// Action IDs for type-safe references throughout the codebase.
const (
	// Backend actions
	ActionBackend          = "backend"
	ActionBackendList      = "backend.list"
	ActionBackendAvailable = "backend.available"
	ActionBackendAdd       = "backend.add"
	ActionBackendRemove    = "backend.remove"
	ActionBackendStatus    = "backend.status"
	ActionBackendAuth      = "backend.auth"

	// Tunnel actions
	ActionTunnel        = "tunnel"
	ActionTunnelList    = "tunnel.list"
	ActionTunnelAdd     = "tunnel.add"
	ActionTunnelRemove  = "tunnel.remove"
	ActionTunnelStart   = "tunnel.start"
	ActionTunnelStop    = "tunnel.stop"
	ActionTunnelRestart = "tunnel.restart"
	ActionTunnelStatus  = "tunnel.status"
	ActionTunnelLogs    = "tunnel.logs"
	ActionTunnelShare   = "tunnel.share"

	ActionTunnelDomain       = "tunnel.domain"
	ActionTunnelDomainAdd    = "tunnel.domain.add"
	ActionTunnelDomainRemove = "tunnel.domain.remove"

	// Reverse tunnel actions
	ActionReverse       = "reverse"
	ActionReverseAdd    = "reverse.add"
	ActionReverseJoin   = "reverse.join"
	ActionReverseList   = "reverse.list"
	ActionReverseStatus = "reverse.status"
	ActionReverseLogs   = "reverse.logs"
	ActionReverseStart  = "reverse.start"
	ActionReverseStop   = "reverse.stop"
	ActionReverseRemove = "reverse.remove"
	ActionReverseShare  = "reverse.share"

	// Router actions
	ActionRouter        = "router"
	ActionRouterStatus  = "router.status"
	ActionRouterStart   = "router.start"
	ActionRouterStop    = "router.stop"
	ActionRouterRestart = "router.restart"
	ActionRouterLogs    = "router.logs"
	ActionRouterMode    = "router.mode"
	ActionRouterSwitch  = "router.switch"

	// Config actions
	ActionConfig         = "config"
	ActionConfigLoad     = "config.load"
	ActionConfigExport   = "config.export"
	ActionConfigValidate = "config.validate"

	// System actions
	ActionInstall   = "install"
	ActionUninstall = "uninstall"
	ActionSSHUsers  = "ssh-users"
	ActionUpdate    = "update"
)
