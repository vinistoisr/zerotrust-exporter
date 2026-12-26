package metrics

// Groups, in the order they appear in the documentation.
const (
	gExporter = "Exporter"
	gTunnels  = "Tunnels"
	gDevices  = "Devices"
	gUsers    = "Users"
	gAccess   = "Access"
	gGateway  = "Gateway"
	gDex      = "DEX"
	gMagicWAN = "Magic WAN"
	gCASB     = "CASB"
	gRisk     = "Risk"
	gShadowIT = "Shadow IT"
	gAccount  = "Account"
	gLogpush  = "Logpush"
)

// Exporter health.
var (
	ExporterUp        = gauge(gExporter, "zerotrust_exporter_up", "Always 1 while the exporter is running. Use zerotrust_exporter_collector_up to see whether data is being collected.")
	BuildInfo         = gauge(gExporter, "zerotrust_exporter_build_info", "Exporter version.", "version", "goversion")
	APICalls          = counter(gExporter, "zerotrust_exporter_api_calls_total", "Requests made to the Cloudflare API, including retries.")
	APIErrors         = counter(gExporter, "zerotrust_exporter_api_errors_total", "Cloudflare API requests that failed.")
	APIRateLimited    = counter(gExporter, "zerotrust_exporter_api_rate_limited_total", "Cloudflare API requests rejected with HTTP 429.")
	CollectorUp       = gauge(gExporter, "zerotrust_exporter_collector_up", "1 if the collector's last run succeeded, 0 if it failed or lacks permission.", "collector")
	CollectorDenied   = gauge(gExporter, "zerotrust_exporter_collector_permission_denied", "1 if the collector is skipped because the API token or the account's plan does not include its data.", "collector")
	CollectorDuration = gauge(gExporter, "zerotrust_exporter_collector_duration_seconds", "How long the collector's last run took.", "collector")
	CollectorSuccess  = gauge(gExporter, "zerotrust_exporter_collector_last_success_timestamp_seconds", "Unix time of the collector's last successful run.", "collector")
	TokenExpiry       = gauge(gExporter, "zerotrust_exporter_api_token_expiry_timestamp_seconds", "Unix time the exporter's own API token expires. Absent if it never expires.")
)

// Tunnels.
var (
	TunnelsUp         = gauge(gTunnels, "zerotrust_tunnels_up", "1 if the tunnel is healthy, otherwise 0.", "id", "name", "type")
	TunnelStatus      = gauge(gTunnels, "zerotrust_tunnel_status", "1 for the tunnel's current status, 0 for the others (healthy, degraded, down, inactive).", "id", "name", "type", "status")
	TunnelConnections = gauge(gTunnels, "zerotrust_tunnel_connections", "Active connections from the tunnel to Cloudflare.", "id", "name", "type")
	TunnelConnectors  = gauge(gTunnels, "zerotrust_tunnel_connectors", "Running connectors (replicas) per software version.", "id", "name", "type", "version")
	TunnelRelease     = gauge(gTunnels, "zerotrust_tunnel_connector_release_timestamp_seconds", "Start of the month the connector's software version was released, from its version number. Cloudflare supports cloudflared for one year after release.", "id", "name", "type", "version")
	PrivateNetwork    = counter(gTunnels, "zerotrust_private_network_bytes_total", "Traffic to private networks through Cloudflare Tunnel since the exporter started. Sampled by Cloudflare, so treat as an estimate.", "on_ramp", "protocol")
	TunnelInactive    = gauge(gTunnels, "zerotrust_tunnel_inactive_since_timestamp_seconds", "Unix time the tunnel lost its last connection. Only present while it has none.", "id", "name", "type")
	TunnelRoutes      = gauge(gTunnels, "zerotrust_tunnel_routes", "Private network routes per tunnel.", "id", "name")
)

// Devices.
var (
	DevicesUp         = gauge(gDevices, "zerotrust_devices_up", "1 for each device connected in the last 10 minutes. Disconnected devices have no series. Needs PERSONAL_DATA.", "device_id", "device_name", "user_email", "colo", "mode", "platform", "version")
	DevicesByStatus   = gauge(gDevices, "zerotrust_devices_by_status", "Devices seen in the last 10 minutes, by connection status.", "status")
	DevicesByMode     = gauge(gDevices, "zerotrust_devices_by_mode", "Devices seen in the last 10 minutes, by client mode.", "mode")
	DevicesByPlatform = gauge(gDevices, "zerotrust_devices_by_platform", "Devices seen in the last 10 minutes, by platform.", "platform")
	DevicesByVersion  = gauge(gDevices, "zerotrust_devices_by_version", "Devices seen in the last 10 minutes, by client version.", "version")
	DevicesByColo     = gauge(gDevices, "zerotrust_devices_by_colo", "Devices seen in the last 10 minutes, by Cloudflare data center.", "colo")
	DevicesRegistered = gauge(gDevices, "zerotrust_devices_registered", "Devices with an active registration, by operating system.", "device_type")
	DeviceLastSeen    = gauge(gDevices, "zerotrust_device_last_seen_timestamp_seconds", "Unix time a registered device was last seen. Needs PERSONAL_DATA.", "device_id", "device_name", "device_type")
	GlobalDisconnect  = gauge(gDevices, "zerotrust_global_disconnect", "1 if the account-wide switch that disconnects every device is on.")

	PostureDevices = gauge(gDevices, "zerotrust_device_posture_devices", "Devices by their latest result for each posture check, over the last 24 hours.", "rule", "type", "result")

	DevicesLatency      = gauge(gDevices, "zerotrust_devices_tunnel_latency_ms", "Device tunnel handshake latency across connected devices, at the given quantile.", "quantile")
	DevicesLoss         = gauge(gDevices, "zerotrust_devices_tunnel_loss_percent", "Device tunnel packet loss across connected devices, at the given quantile.", "quantile")
	DevicesByConnection = gauge(gDevices, "zerotrust_devices_by_connection_type", "Connected devices, by network connection such as Wi-Fi or Ethernet.", "type")
	DevicesByProtocol   = gauge(gDevices, "zerotrust_devices_by_tunnel_protocol", "Connected devices, by tunnel protocol.", "protocol")
	DevicesByISP        = gauge(gDevices, "zerotrust_devices_by_isp", "Connected devices, by internet provider and its country. Needs PERSONAL_DATA.", "isp", "country")
	DevicesBySetting    = gauge(gDevices, "zerotrust_devices_by_setting", "Connected devices, by the value of a protection setting: firewall, always_on or switch_locked.", "setting", "value")
	ClientEvents        = counter(gDevices, "zerotrust_device_client_events_total", "Events reported by the device client since the exporter started.", "event", "level")

	DeviceCPU     = gauge(gDevices, "zerotrust_device_cpu_percent", "Device CPU use. Needs DEVICE_HEALTH and PERSONAL_DATA.", "device_id", "device_name")
	DeviceRAM     = gauge(gDevices, "zerotrust_device_memory_percent", "Device memory use. Needs DEVICE_HEALTH and PERSONAL_DATA.", "device_id", "device_name")
	DeviceDisk    = gauge(gDevices, "zerotrust_device_disk_percent", "Device disk use. Needs DEVICE_HEALTH and PERSONAL_DATA.", "device_id", "device_name")
	DeviceBattery = gauge(gDevices, "zerotrust_device_battery_percent", "Device battery level. Needs DEVICE_HEALTH and PERSONAL_DATA.", "device_id", "device_name")
	DeviceWifi    = gauge(gDevices, "zerotrust_device_wifi_strength_dbm", "Device Wi-Fi signal strength. Needs DEVICE_HEALTH and PERSONAL_DATA.", "device_id", "device_name")
)

// Users and seats.
var (
	UsersUp   = gauge(gUsers, "zerotrust_users_up", "1 for each user with a connected device. Needs PERSONAL_DATA and the devices collector.", "gateway_seat", "access_seat", "user_id", "user_email")
	Users     = gauge(gUsers, "zerotrust_users", "Users known to the account.")
	SeatsUsed = gauge(gUsers, "zerotrust_seats_used", "Users holding a seat. A user with both kinds is counted once in type=\"any\".", "type")
)

// Access.
var (
	AccessApps               = gauge(gAccess, "zerotrust_access_applications", "Access applications, by type.", "type")
	AccessAppInfo            = gauge(gAccess, "zerotrust_access_application_info", "Always 1. Join on app_id to add names to zerotrust_access_logins_total.", "app_id", "name", "type")
	AccessLogins             = counter(gAccess, "zerotrust_access_logins_total", "Access login attempts since the exporter started, by result.", "result", "identity_provider", "app_id")
	AccessCountry            = counter(gAccess, "zerotrust_access_logins_by_country_total", "Access login attempts since the exporter started, by country code.", "country", "result")
	AccessBypass             = gauge(gAccess, "zerotrust_access_application_bypass", "1 for each application with a policy that lets everyone bypass Access.", "app_id", "name")
	ServiceTokenExpiry       = gauge(gAccess, "zerotrust_access_service_token_expiry_timestamp_seconds", "Unix time the service token expires.", "id", "name")
	ServiceTokenLastSeen     = gauge(gAccess, "zerotrust_access_service_token_last_seen_timestamp_seconds", "Unix time the service token was last used.", "id", "name")
	ServiceTokenLeakReported = gauge(gAccess, "zerotrust_access_service_token_leak_reported", "1 if a secret scanning partner reported this token's secret as leaked.", "id", "name")
	AccessCertExpiry         = gauge(gAccess, "zerotrust_access_mtls_certificate_expiry_timestamp_seconds", "Unix time the mTLS certificate expires.", "id", "name")
	SAMLCertExpiry           = gauge(gAccess, "zerotrust_access_saml_certificate_expiry_timestamp_seconds", "Unix time the current SAML encryption certificate expires.", "id")
)

// Gateway.
var (
	GatewayDNS         = counter(gGateway, "zerotrust_gateway_dns_queries_total", "DNS queries since the exporter started, by outcome. Cloudflare samples busy accounts, so treat as an estimate.", "action", "decision", "policy")
	GatewayDNSCategory = counter(gGateway, "zerotrust_gateway_dns_queries_by_category_total", "DNS queries since the exporter started, by content category. A query can be in several categories, so do not add them up.", "category", "action")
	GatewayDNSLocation = counter(gGateway, "zerotrust_gateway_dns_queries_by_location_total", "DNS queries since the exporter started, by DNS location.", "location", "action")
	GatewayDNSLatency  = gauge(gGateway, "zerotrust_gateway_dns_policy_latency_ms", "Time Gateway took to evaluate DNS policies over the last 15 minutes, at the given quantile.", "quantile")
	GatewayResolver    = gauge(gGateway, "zerotrust_gateway_custom_resolver_latency_ms", "Average response time of each custom DNS resolver over the last 15 minutes.", "resolver")
	IsolationSessions  = counter(gGateway, "zerotrust_browser_isolation_sessions_total", "Browser isolation sessions since the exporter started.")
	IsolationActions   = counter(gGateway, "zerotrust_browser_isolation_actions_total", "Copy, paste, download, upload and print attempts in isolated browsers since the exporter started.", "type", "decision")
	GatewayHTTP        = counter(gGateway, "zerotrust_gateway_http_requests_total", "HTTP requests since the exporter started, by action. Sampled, as above.", "action")
	GatewayNetwork     = counter(gGateway, "zerotrust_gateway_network_sessions_total", "Network sessions since the exporter started, by action. Sampled, as above.", "action", "transport")
	GatewayRules       = gauge(gGateway, "zerotrust_gateway_rules", "Gateway policies.", "action", "enabled")
	GatewayRuleWarn    = gauge(gGateway, "zerotrust_gateway_rule_warning", "1 for each policy Cloudflare flags as misconfigured.", "id", "name")
	GatewayCertExpiry  = gauge(gGateway, "zerotrust_gateway_certificate_expiry_timestamp_seconds", "Unix time the TLS inspection certificate expires.", "id", "type", "in_use")
)

// Shadow IT: applications Gateway has seen people use.
var (
	ShadowApps  = gauge(gShadowIT, "zerotrust_shadow_it_applications", "Applications used in the last 24 hours, by review status.", "status")
	ShadowUsers = gauge(gShadowIT, "zerotrust_shadow_it_users", "People who used an application in the last 24 hours, by the application's review status.", "status")
	ShadowBytes = gauge(gShadowIT, "zerotrust_shadow_it_bytes", "Data exchanged with applications in the last 24 hours, by review status.", "status", "direction")
)

// Account activity and log delivery.
var (
	AuditEvents    = counter(gAccount, "zerotrust_account_audit_events_total", "Audit log entries for the whole Cloudflare account since the exporter started.", "product", "action", "result")
	LogpushUploads = counter(gLogpush, "zerotrust_logpush_uploads_total", "Logpush uploads since the exporter started. The result is delivered, retried, or lost.", "job_id", "destination", "result")
	LogpushBytes   = counter(gLogpush, "zerotrust_logpush_delivered_bytes_total", "Data delivered by Logpush since the exporter started, before compression.", "job_id", "destination")
)

// DEX.
var (
	DexAvg          = gauge(gDex, "zerotrust_dex_test_1h_avg_ms", "Average test time over the last hour.", "test_id", "test_name", "description", "host", "kind")
	DexAvailability = gauge(gDex, "zerotrust_dex_http_availability_percent", "Latest HTTP test availability.", "test_id", "test_name", "host")
	DexFetch        = gauge(gDex, "zerotrust_dex_http_fetch_ms", "Latest HTTP test total fetch time.", "test_id", "test_name", "host")
	DexServer       = gauge(gDex, "zerotrust_dex_http_server_response_ms", "Latest HTTP test server response time.", "test_id", "test_name", "host")
	DexDNS          = gauge(gDex, "zerotrust_dex_http_dns_response_ms", "Latest HTTP test DNS response time.", "test_id", "test_name", "host")
	DexFetchQ       = gauge(gDex, "zerotrust_dex_http_fetch_quantile_ms", "HTTP test total fetch time across all devices over the last 15 minutes, at the given quantile.", "test_id", "test_name", "quantile")
	TraceRTTQ       = gauge(gDex, "zerotrust_dex_traceroute_rtt_quantile_ms", "Traceroute round-trip time across all devices over the last 15 minutes, at the given quantile.", "test_id", "test_name", "quantile")
	DexDevices      = gauge(gDex, "zerotrust_dex_test_devices", "Devices that ran the test in the last 15 minutes.", "test_id", "test_name")
	TraceRTT        = gauge(gDex, "zerotrust_traceroute_rtt", "Latest traceroute round-trip time in milliseconds.", "test_id", "test_name", "host")
	TraceHops       = gauge(gDex, "zerotrust_traceroute_hops", "Latest traceroute hop count.", "test_id", "test_name", "host")
	TraceLoss       = gauge(gDex, "zerotrust_traceroute_packet_loss", "Latest traceroute packet loss percentage.", "test_id", "test_name", "host")
	TraceAvail      = gauge(gDex, "zerotrust_traceroute_availability", "Latest traceroute availability percentage.", "test_id", "test_name", "host")
)

// Magic WAN.
var (
	MagicHealth    = gauge(gMagicWAN, "zerotrust_magic_wan_tunnel_health", "Tunnel health averaged across Cloudflare data centers: 1 healthy, 0.5 degraded, 0 down.", "name")
	MagicColos     = gauge(gMagicWAN, "zerotrust_magic_wan_tunnel_colos", "Data centers reporting the tunnel in each state.", "name", "state")
	MagicBytes     = counter(gMagicWAN, "zerotrust_magic_wan_tunnel_bytes_total", "Tunnel traffic since the exporter started.", "name", "direction")
	MagicPackets   = counter(gMagicWAN, "zerotrust_magic_wan_tunnel_packets_total", "Tunnel packets since the exporter started.", "name", "direction")
	MagicHeartbeat = gauge(gMagicWAN, "zerotrust_magic_wan_connector_last_heartbeat_timestamp_seconds", "Unix time of the connector's last heartbeat.", "id", "serial_number", "version")
)

// CASB and user risk.
var (
	CASBIntegrations = gauge(gCASB, "zerotrust_casb_integrations", "SaaS and cloud integrations, by application and health.", "application", "status")
	CASBFindings     = gauge(gCASB, "zerotrust_casb_active_findings", "Active security findings, by severity. Ignored findings are excluded.", "vendor", "severity")
	RiskUsers        = gauge(gRisk, "zerotrust_risk_users", "Users with risk events, by highest risk level.", "level")
)
