// Package settings declares huddle-go's own configuration on go-web-base
// core's Options.Settings (IMM-2288) and reads it back as a typed Config.
//
// Core owns nine settings (addr, log_level, redis_addr, redis_password,
// database_dsn, admin_sub, google_client_id, google_client_secret,
// google_redirect_uri; CoreKeys). The rest, 28, are declared here with no
// feature prefix, so each keeps the variable it always had: key
// runtime_driver is HUDDLE_RUNTIME_DRIVER (ADR D4). A key is also the flag
// --runtime-driver, except the one secret (credentials_key), which is read
// from the environment only, so it never shows in process args.
//
// Core's settings read integers and booleans without complaint when the
// value is garbage (it gives 0 and false), which would turn a typo in
// HUDDLE_VOLUMES_ENABLED into a quietly disabled feature. So every setting
// here that is not a plain string is declared as a string and parsed
// strictly by Load, which refuses what the old loader refused.
package settings

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/andrewmyhre/go-web-base/core/app"
	"github.com/andrewmyhre/huddle/harness/runtime"
)

// EnvPrefix is the prefix of every environment variable the configuration
// is read from, and app.Options.EnvPrefix.
const EnvPrefix = "HUDDLE"

// The settings core declares itself. The app reads none of them through
// Config; they are listed so the deploy manifests can be checked against
// every name the server reads.
const (
	AddrKey               = "addr"
	LogLevelKey           = "log_level"
	RedisAddrKey          = "redis_addr"
	RedisPasswordKey      = "redis_password"
	DatabaseDSNKey        = "database_dsn"
	AdminSubKey           = "admin_sub"
	GoogleClientIDKey     = "google_client_id"
	GoogleClientSecretKey = "google_client_secret"
	GoogleRedirectURIKey  = "google_redirect_uri"
)

// Configuration keys of the settings declared here. The environment variable
// for a key is EnvPrefix, an underscore and the key in upper case, e.g.
// HUDDLE_RUNTIME_DRIVER.
const (
	// SignupKey is the sign-up switch (IMM-2246): invite-only (the
	// default) or open. Environment HUDDLE_SIGNUP, flag --signup.
	SignupKey = "signup"
	// CredentialsKeyKey is the AES-256-GCM key provider credentials are
	// sealed with at rest (secretbox/): 32 random bytes, standard base64. It
	// is read from HUDDLE_CREDENTIALS_KEY only, never a flag, so it does not
	// appear in process listings or pod args. The server refuses to start
	// without a valid one when a database is configured.
	CredentialsKeyKey = "credentials_key"
	// VolumesEnabledKey turns on each project's Kubernetes volumes: create
	// provisions a files and a sessions PersistentVolumeClaim, delete
	// removes them (volumes/). It needs in-cluster credentials allowed to
	// manage claims, so it is off by default and the server refuses to start
	// with it on outside a cluster.
	VolumesEnabledKey = "volumes_enabled"
	// FilesStorageClassKey and SessionsStorageClassKey are the storage
	// classes of the two claims. The files claim is ReadWriteMany, so its
	// class defaults to nfs (volumes.DefaultFilesStorageClass); the sessions
	// claim's defaults to longhorn (volumes.DefaultSessionsStorageClass,
	// IMM-3134), a network class that does not pin pods to one node.
	FilesStorageClassKey    = "volumes_files_storage_class"
	SessionsStorageClassKey = "volumes_sessions_storage_class"
	// FilesAccessModeKey is the files claim's access mode: ReadWriteMany
	// (the default, for the RWX class and the files broker) or ReadWriteOnce
	// (the mode the claims were made in before IMM-2422). It is immutable on
	// a claim, so changing it needs each existing files claim deleted once.
	FilesAccessModeKey = "volumes_files_access_mode"
	// SessionsAccessModeKey is the sessions claim's access mode (IMM-3134):
	// ReadWriteMany by default, so the sessions of one project can run on
	// different nodes, or ReadWriteOnce. Immutable on a claim: changing it
	// needs each existing sessions claim replaced once.
	SessionsAccessModeKey = "volumes_sessions_access_mode"
	// FilesSizeKey and SessionsSizeKey are the claims' sizes, as Kubernetes
	// quantities (5Gi and 1Gi by default).
	FilesSizeKey    = "volumes_files_size"
	SessionsSizeKey = "volumes_sessions_size"
	// RepoWorkspaceClassKey and RepoWorkspaceSizeKey are the install default
	// class (longhorn) and size (10Gi) of a session's repository workspace
	// claim (IMM-3134). The GitHub integration's global config values
	// repo_workspace_class and repo_workspace_size win when set.
	RepoWorkspaceClassKey = "repo_workspace_class"
	RepoWorkspaceSizeKey  = "repo_workspace_size"
	// ClaudeAuthStorageClassKey is the storage class of a Claude
	// subscription's auth volume (IMM-2956). It defaults to longhorn
	// (volumes.DefaultClaudeAuthStorageClass), whose reclaim policy is
	// Delete: deleting a subscription must delete its credential. A class
	// that retains volumes (nfs) is refused at startup.
	ClaudeAuthStorageClassKey = "claude_auth_storage_class"
	// AgentsNamespaceKey is the namespace harness pods run in and, because
	// a pod can only mount claims in its own namespace, the namespace the
	// project claims are provisioned in. Empty is the API's own namespace.
	AgentsNamespaceKey = "agents_namespace"
	// RuntimeDriverKey selects the harness runtime driver: local (a child
	// process, the default) or kubernetes (a pod per launch,
	// harness/runtime/kube).
	RuntimeDriverKey = "runtime_driver"
	// KubeImageRepoKey is the only image repository the kubernetes driver
	// runs harness images from; DefaultKubeImageRepo by default. There is
	// one harness image per SDK, each in its own repository.
	KubeImageRepoKey = "runtime_kubernetes_image_repo"
	// KubeImagePrefixKey is the allowed registry path prefix of catalog
	// harness images (IMM-2482), e.g. 192.168.77.10:30500/huddle-go-harness-:
	// the global Admin may add an image only as this prefix, one repository
	// name component and an @sha256: digest, and the kubernetes driver and
	// the agents admission policy admit the same. Empty (the default) turns
	// the catalog's own images off; the stock image is unaffected.
	KubeImagePrefixKey = "runtime_kubernetes_image_prefix"
	// KubeImageRegistrySchemeKey is how the API reaches the registry the image
	// prefix names, when it checks that a catalog image's digest exists
	// (IMM-2924): http (the default; the local registry is plain HTTP, as
	// the cluster pulls from it) or https.
	KubeImageRegistrySchemeKey = "runtime_kubernetes_image_registry_scheme"
	// KubeTypeImagesKey is the catalog images the deploy resolved, one per
	// type huddle-containers builds (IMM-3053, IMM-3091), as
	// type=reference,type=reference. Empty (the default) names none.
	KubeTypeImagesKey = "runtime_kubernetes_type_images"
	// KubeHarnessCLIImageKey is the harness CLI image (IMM-3087, epic
	// IMM-3084): a digest-pinned reference under KubeImagePrefixKey, which an
	// init container copies /harness out of into a read-only emptyDir the
	// agent container mounts. A launch of any catalog image but the stock one
	// injects it (IMM-3112); the stock image keeps the harness baked in. Empty
	// (the default) injects nothing, so a catalog image cannot launch.
	KubeHarnessCLIImageKey = "runtime_kubernetes_harness_cli_image"
	// KubeHubNamespaceKey, KubeHubPodLabelsKey and KubeHubPortKey say where
	// the hub runs, for the harness NetworkPolicy: its namespace (empty is
	// the API's own), its pod labels as k=v,k=v and its TCP port.
	KubeHubNamespaceKey = "runtime_kubernetes_hub_namespace"
	KubeHubPodLabelsKey = "runtime_kubernetes_hub_pod_labels"
	KubeHubPortKey      = "runtime_kubernetes_hub_port"
	// KubeEgressProxyKey locates the provider egress proxy's pods for the
	// harness NetworkPolicy (IMM-3319), as namespace:port (the chart sets
	// it with egressProxy.enabled). A launch then reaches its provider
	// through the proxy and its policy names the proxy Service, not the
	// provider's address. Empty keeps the provider address pins.
	KubeEgressProxyKey = "runtime_kubernetes_egress_proxy"
	// KubeEnvKey names this install (dev, prod) on every harness pod as
	// huddle-go/env (IMM-3203), so pods can be filtered across the cluster.
	// A label value; empty leaves the label off.
	KubeEnvKey = "runtime_kubernetes_env"
	// KubeMemoryRequestKey is the memory request of every harness container
	// and a floor under an image's own (IMM-3205); empty keeps the driver
	// default. KubePreferredNodesKey is the preferred node affinity of harness
	// and login pods, terms `key NotIn v1,v2` separated by ";" (IMM-3205);
	// empty sets none. Both are checked when the API starts.
	KubeMemoryRequestKey  = "runtime_kubernetes_memory_request"
	KubePreferredNodesKey = "runtime_kubernetes_preferred_nodes"
	// KubeRequiredNodesKey is the REQUIRED node affinity of harness and login
	// pods, same syntax (IMM-3621); empty sets none.
	KubeRequiredNodesKey = "runtime_kubernetes_required_nodes"
	// HubListenAddrKey is where serve's HarnessHub gRPC server listens
	// (DefaultHubListenAddr by default), on its own listener beside the
	// HTTP one. HubAdvertiseAddrKey is the host:port each harness is told
	// to dial (HUDDLE_HUB_ADDR in the harness): with the kubernetes driver
	// it must be set, to an address that reaches the hub from the agents
	// namespace (in dev the API Service's hub port); empty, which only the
	// local driver accepts, is 127.0.0.1 on the listening port.
	HubListenAddrKey    = "hub_listen_addr"
	HubAdvertiseAddrKey = "hub_advertise_addr"
	// KubeProviderEgressKey lists the provider endpoints a harness may
	// reach besides the hub and DNS, as cidr:port,cidr:port.
	KubeProviderEgressKey = "runtime_kubernetes_provider_egress"
	// KubePrivateProviderEgressKey lists private provider endpoints a
	// harness may reach besides the hub and DNS, as cidr:port,cidr:port.
	// Unlike KubeProviderEgressKey each must be one private host (an IPv4
	// /32 or IPv6 /128), e.g. the dev llama-swap model gateway
	// (192.168.77.11/32:9100). The agents admission policy
	// (charts/huddle-platform/templates/agents-policy.yaml) admits only the exact entries it
	// names, so adding one here also means adding it there.
	KubePrivateProviderEgressKey = "runtime_kubernetes_private_provider_egress"
	// KubeAPIServerEgressKey is the kube-apiserver endpoint every launch may
	// reach (IMM-2763), one private host and its port as cidr:port
	// (192.168.77.10/32:6443), the address of the `kubernetes` Service's
	// endpoint. Empty means no per-launch rule, NOT no access: the
	// static CiliumNetworkPolicy harness-apiserver-egress (IMM-2912) still allows
	// it until an admin deletes that policy. The agents admission policy
	// admits only the exact endpoint it names. Under Cilium a plain ipBlock never
	// selects the API server's kube-apiserver identity; deploy/*/agents-apiserver-cnp.yaml
	// is the allow that does (IMM-2912, docs/harness-runtime-kubernetes.md).
	KubeAPIServerEgressKey = "runtime_kubernetes_apiserver_egress"
	// KubeEgressFloorCIDRsKey lists the cluster's own IPv4 ranges (the pod
	// pool, the Service range, every node address as /32, and 172.16.0.0/12 for docker bridges) as
	// cidr,cidr (IMM-2762). A project's custom CIDR egress rule may never
	// open them: one inside is refused, one that contains them is built
	// with them as except. Empty turns custom CIDR rules off. The agents
	// admission policy's variables.floorCIDRs must name the same blocks.
	KubeEgressFloorCIDRsKey = "runtime_kubernetes_egress_floor_cidrs"
	// KubeStartDeadlineKey is how long a harness pod may take to reach
	// Running before the driver reports it failed and deletes it, as a Go
	// duration (DefaultKubeStartDeadline by default).
	KubeStartDeadlineKey = "runtime_kubernetes_start_deadline"
	// PersonalOrgBackfillKey switches on the one-shot startup job that gives
	// every existing user a personal organization (IMM-2740, plan item 3h of
	// docs/personal-organization.md). Off by default, and switched on per
	// environment only after the path-form fix (IMM-2736) is deployed there:
	// the job makes the instance count jump at once. The job writes a
	// completion record, so leaving it on after the run does nothing.
	PersonalOrgBackfillKey = "personal_org_backfill"
	// SessionsReposRetentionKey is how long a session's repository workspace
	// (its /repos claim) is kept once nothing mounts it (IMM-3136), as a Go
	// duration (DefaultSessionsReposRetention by default). Past it the sweep
	// deletes the claim; the session stays, and a resume clones afresh. A
	// stopped or failed session's claim goes after SessionsReposEndedGrace
	// instead. 0 turns the sweep off. Environment
	// HUDDLE_SESSIONS_REPOS_RETENTION.
	SessionsReposRetentionKey = "sessions_repos_retention"
	// KubeLaunchEgressKey turns on per-launch provider egress (IMM-2260):
	// each launch's NetworkPolicy also allows the launching provider's own
	// resolved addresses. Off by default; the operator lists still apply.
	KubeLaunchEgressKey = "runtime_kubernetes_launch_egress"
	// KubeEgressDiscoveryKey turns on egress discovery (IMM-2462, ADR 0002
	// 3.1): the API watches the cluster's namespaces, Services,
	// EndpointSlices and nodes so a project's Network tab can offer them.
	// Off by default, so an install opts in to the read-only ClusterRole
	// (charts/huddle-platform/templates/api-egress-discovery-rbac.yaml) an admin applies first.
	// Needs the kubernetes driver.
	KubeEgressDiscoveryKey = "runtime_kubernetes_egress_discovery"
	// LabClaudeImageKey is the full image reference (repository plus :tag
	// or @digest) conversations run the Claude harness from with the
	// kubernetes driver, e.g. DefaultKubeImageRepo + ":<commit sha>".
	// LabClaudeCommandKey is the argv the local driver runs it with, split
	// on spaces, e.g. "node harnesses/claude/dist/main.js". Each is empty by
	// default; a conversation for a harness with neither set is refused.
	LabClaudeImageKey   = "lab_claude_image"
	LabClaudeCommandKey = "lab_claude_command"
	// PermissionTimeoutKey is how long a conversation's permission prompt
	// may go unanswered before Huddle denies it (IMM-2012), and an agent's
	// question before Huddle times it out (IMM-2177; one setting for both,
	// since both hold a turn and its provider slot), as a Go duration
	// (DefaultPermissionTimeout by default). It must be at least
	// MinPermissionTimeout, so a prompt is never denied before a person can
	// read it (which would quietly turn prompts off), and below
	// MaxPermissionTimeout, since an unanswered prompt holds its turn and
	// provider slot until it is decided.
	PermissionTimeoutKey = "permission_timeout"
	// SessionsChildRetentionKey is how long a sub-agent session (one another
	// session dispatched) is kept after it ended, stopped or failed, before a
	// sweep deletes it with its messages and events (IMM-3115), as a Go
	// duration (DefaultSessionsChildRetention by default). 0 keeps them for
	// good. Top-level sessions are never deleted by it. Environment
	// HUDDLE_SESSIONS_CHILD_RETENTION.
	SessionsChildRetentionKey = "sessions_child_retention"
	// SessionIdleReleaseKey is how long a session may sit idle (no turn, no
	// held prompt, no sub-agent, no shell) before its harness pod is released
	// (IMM-3641), as a Go duration (DefaultSessionIdleRelease by default). The
	// session ends idle and the next message starts a fresh pod. 0 disables the
	// release. Environment HUDDLE_SESSION_IDLE_RELEASE.
	SessionIdleReleaseKey = "session_idle_release"
	// SessionTranscriptRetentionKey is how long a session may go unwritten
	// before its Claude transcript is removed from the project's sessions
	// volume (IMM-3675), as a Go duration (DefaultSessionTranscriptRetention by
	// default). The next launch in the project removes it; the session stays
	// listed and resumes from its stored events with no earlier agent memory.
	// 0 keeps idle transcripts. Deleted sessions' transcripts go regardless.
	// Environment HUDDLE_SESSION_TRANSCRIPT_RETENTION.
	SessionTranscriptRetentionKey = "session_transcript_retention"
	// NotificationClosedRetentionKey, NotificationReadRetentionKey and
	// NotificationCreatedRetentionKey are the notification retention rules
	// (IMM-3440, docs/design/notifications.md section 5): a row dismissed or
	// resolved that long ago, an unresolved row read that long ago, and any row
	// created that long ago is deleted by the hourly sweep. Each is a Go
	// duration; 0 switches that rule off. NotificationRowCapKey is how many
	// rows one person keeps (0 switches the cap off). Environment
	// HUDDLE_NOTIFICATIONS_CLOSED_RETENTION and so on.
	NotificationClosedRetentionKey  = "notifications_closed_retention"
	NotificationReadRetentionKey    = "notifications_read_retention"
	NotificationCreatedRetentionKey = "notifications_created_retention"
	NotificationRowCapKey           = "notifications_row_cap"
	// AttachmentOriginsKey lists the origins a message's attachments may
	// be fetched from (IMM-2220): comma separated scheme://host[:port],
	// https, or http for an in-cluster store. Empty refuses every
	// attachment.
	AttachmentOriginsKey = "attachment_origins"
	// AttachmentPrivateCIDRsKey lists the networks an attachment fetch may connect
	// into although they are loopback, private or link-local (IMM-2220):
	// comma separated CIDRs, such as an in-cluster store's service range.
	AttachmentPrivateCIDRsKey = "attachment_private_cidrs"
	// ProviderPrivateCIDRsKey lists the networks the API's own fetches from a
	// provider's base URL (the models listing) may connect into although they
	// are loopback, private or link-local (IMM-2259): comma separated CIDRs,
	// such as llama-swap's /32 on homelab. Empty refuses every non-public address.
	ProviderPrivateCIDRsKey = "provider_private_cidrs"
	// OrgProviderPrivateCIDRsKey is the same list for an ORGANIZATION's
	// providers (IMM-2732). ProviderPrivateCIDRsKey now applies to install
	// providers only, so a cloud operator can let the Admin use a private
	// llama-swap address without opening it to every organization. Empty
	// (the default) refuses every non-public address for organization
	// providers. Environment HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS.
	//
	// Deprecated (IMM-3318): both lists are install-admin settings in the
	// database now. The environment values are read only to seed an empty
	// setting once at startup, then ignored.
	OrgProviderPrivateCIDRsKey = "org_provider_private_cidrs"
	// EgressProxyURLKey is the provider egress proxy's address (IMM-3318),
	// such as http://huddle-egress-proxy.<namespace>.svc.cluster.local:3128.
	// Empty (the default) leaves the API dialing providers directly, behind
	// its own URL check. Environment HUDDLE_EGRESS_PROXY_URL.
	EgressProxyURLKey = "egress_proxy_url"
	// EgressProxyKeyKey is the key the API signs the proxy's tokens with, the
	// same Secret value the proxy verifies with (at least
	// egressproxy.MinKeyLen bytes). Read from HUDDLE_EGRESS_PROXY_KEY only,
	// never a flag; required when the URL is set.
	EgressProxyKeyKey = "egress_proxy_key"
	// FilesBrokerURLKey is the base URL of the files broker (huddle-files,
	// IMM-2425), http or https. Empty disables the broker: project create
	// and delete skip it and the files routes have nothing to talk to.
	// Environment HUDDLE_FILES_BROKER_URL.
	FilesBrokerURLKey = "files_broker_url"
	// FilesTokenKey is the bearer token the broker requires. It is read from
	// HUDDLE_FILES_TOKEN only, never a flag, and must hold at least
	// MinFilesTokenBytes bytes (after trimming whitespace) when the broker
	// URL is set. A URL with no token (blank or unset) is allowed and leaves
	// the broker disabled, so a pod whose optional Secret is not there yet
	// still starts and the files routes answer 503 (IMM-2450); a token that is
	// present but short is a refusal.
	FilesTokenKey = "files_token"
	// FilesVolumePodImageKey is the files broker image (repository@sha256:...)
	// the API starts one pod of per volume that is not served by the shared
	// broker (IMM-3320, docs/files-broker.md). Empty (the default) keeps only
	// nfs volumes browsable. Needs the files broker URL and token, and the
	// agents namespace. Environment HUDDLE_FILES_VOLUME_POD_IMAGE.
	FilesVolumePodImageKey = "files_volume_pod_image"
	// FilesVolumePodMaxKey caps the per-volume broker pods alive at once
	// (IMM-3320); it must equal the platform chart's filesBroker.maxVolumePods,
	// which sizes the agents quota. Empty or 0 is the built-in 4. Environment
	// HUDDLE_FILES_VOLUME_POD_MAX.
	FilesVolumePodMaxKey = "files_volume_pod_max"
	// MCPOAuthCallbackURLKey is the absolute public url of the MCP OAuth
	// callback, https://<host>/api/v1/mcp/oauth/callback (IMM-2674): where
	// an MCP server's authorization server sends the browser back. Empty
	// switches connecting MCP servers off (the connect route answers 503).
	// Environment HUDDLE_MCP_OAUTH_CALLBACK_URL.
	MCPOAuthCallbackURLKey = "mcp_oauth_callback_url"
	// PublicURLKey is the address people reach this instance at, such as
	// https://huddle.example (IMM-2690): the sign-in link in an invitation
	// email. Empty means invitation emails cannot be sent. Environment
	// HUDDLE_PUBLIC_URL.
	PublicURLKey = "public_url"
	// InviteEmailFromKey is the From address of invitation emails
	// (IMM-2690), which must be an address SES may send from. Environment
	// HUDDLE_INVITE_EMAIL_FROM.
	InviteEmailFromKey = "invite_email_from"
	// SESRegionKey, SESAccessKeyIDKey and SESSecretAccessKeyKey are the
	// Amazon SES credential invitation emails are sent with (IMM-2690). All
	// three unset means invitation emails are not configured: invitations
	// still work and show "email not configured". The key id and secret are
	// read from the environment only.
	SESRegionKey          = "ses_region"
	SESAccessKeyIDKey     = "ses_access_key_id"
	SESSecretAccessKeyKey = "ses_secret_access_key"
)

// DefaultInviteEmailFrom is the From address of invitation emails.
const DefaultInviteEmailFrom = "rik@immutablesoftware.dev"

// MinFilesTokenBytes is the shortest broker token accepted; the broker
// refuses to start with a shorter one too.
const MinFilesTokenBytes = 32

// MinEgressProxyKeyBytes is the shortest egress proxy key accepted
// (egressproxy.MinKeyLen; the proxy refuses a shorter one too).
const MinEgressProxyKeyBytes = 32

// CoreKeys are the settings core declares.
var CoreKeys = []string{
	AddrKey, LogLevelKey, RedisAddrKey, RedisPasswordKey, DatabaseDSNKey, AdminSubKey,
	GoogleClientIDKey, GoogleClientSecretKey, GoogleRedirectURIKey,
}

// AppKeys are the settings declared here, in declaration order.
var AppKeys = []string{
	SignupKey, CredentialsKeyKey, VolumesEnabledKey, FilesStorageClassKey, SessionsStorageClassKey,
	FilesAccessModeKey, SessionsAccessModeKey, FilesSizeKey, SessionsSizeKey, RepoWorkspaceClassKey, RepoWorkspaceSizeKey, ClaudeAuthStorageClassKey, AgentsNamespaceKey, RuntimeDriverKey, KubeImageRepoKey, KubeImagePrefixKey, KubeImageRegistrySchemeKey, KubeTypeImagesKey, KubeHarnessCLIImageKey,
	KubeHubNamespaceKey, KubeHubPodLabelsKey, KubeHubPortKey, KubeEgressProxyKey, KubeEnvKey, KubeMemoryRequestKey, KubePreferredNodesKey, KubeRequiredNodesKey, HubListenAddrKey, HubAdvertiseAddrKey,
	KubeProviderEgressKey, KubePrivateProviderEgressKey, KubeAPIServerEgressKey, KubeEgressFloorCIDRsKey, KubeStartDeadlineKey, KubeLaunchEgressKey,
	KubeEgressDiscoveryKey, LabClaudeImageKey, LabClaudeCommandKey, PermissionTimeoutKey, SessionsChildRetentionKey, SessionIdleReleaseKey, SessionTranscriptRetentionKey, NotificationClosedRetentionKey, NotificationReadRetentionKey, NotificationCreatedRetentionKey, NotificationRowCapKey, AttachmentOriginsKey,
	AttachmentPrivateCIDRsKey, ProviderPrivateCIDRsKey, OrgProviderPrivateCIDRsKey, FilesBrokerURLKey, FilesTokenKey, FilesVolumePodImageKey, FilesVolumePodMaxKey, EgressProxyURLKey, EgressProxyKeyKey,
	MCPOAuthCallbackURLKey, PersonalOrgBackfillKey,
	PublicURLKey, InviteEmailFromKey, SESRegionKey, SESAccessKeyIDKey, SESSecretAccessKeyKey,
	SessionsReposRetentionKey,
}

// Secrets are the keys read from the environment only: no flag.
var Secrets = []string{RedisPasswordKey, GoogleClientSecretKey, CredentialsKeyKey, FilesTokenKey, EgressProxyKeyKey, SESAccessKeyIDKey, SESSecretAccessKeyKey}

// DefaultKubeImageRepo is the Claude SDK harness image repository (built by
// IMM-2086), the first of one image per SDK.
const DefaultKubeImageRepo = "registry.example.com:30500/huddle-go-harness-claude"

// DefaultKubeStartDeadline is KubeStartDeadlineKey's default.
const DefaultKubeStartDeadline = 2 * time.Minute

// DefaultPermissionTimeout is PermissionTimeoutKey's default. Ten minutes
// leaves a person who was notified on a phone time to open the prompt, and
// bounds what one ignored prompt costs: its turn holds a provider slot, so at
// a concurrency limit of 1 every other conversation on that
// provider waits behind it.
const DefaultPermissionTimeout = 10 * time.Minute

// MinPermissionTimeout is the shortest PermissionTimeoutKey accepted.
const MinPermissionTimeout = 10 * time.Second

// MaxPermissionTimeout bounds PermissionTimeoutKey from above: it must be
// below this. It was the conversation max run until IMM-2201 removed that
// (a conversation now runs while its harness is alive); the bound stays,
// since an unanswered prompt holds a provider slot for as long as it waits.
const MaxPermissionTimeout = 2 * time.Hour

// DefaultSessionsChildRetention is SessionsChildRetentionKey's default: an
// hour leaves time to open a finished sub-agent from its parent's stream, and
// keeps a busy parent's agent list from filling with dead ones.
const DefaultSessionsChildRetention = time.Hour

// DefaultSessionTranscriptRetention is SessionTranscriptRetentionKey's default
// (IMM-3675): a week, long enough that a session a person comes back to in
// the week still resumes with its earlier turns.
const DefaultSessionTranscriptRetention = 7 * 24 * time.Hour

// DefaultSessionIdleRelease is SessionIdleReleaseKey's default (IMM-3641): an
// idle session holds a 5Gi pod, and half an hour is long enough that a person
// pausing between messages rarely meets the cold start.
const DefaultSessionIdleRelease = 30 * time.Minute

// Defaults of the notification retention rules (IMM-3440): 30 days after a
// row was dismissed or resolved, 90 days after an unresolved row was read,
// 180 days after it was created, and at most 200 rows per person.
const (
	DefaultNotificationClosedRetention  = 30 * 24 * time.Hour
	DefaultNotificationReadRetention    = 90 * 24 * time.Hour
	DefaultNotificationCreatedRetention = 180 * 24 * time.Hour
	DefaultNotificationRowCap           = 200
)

// HubAdvertiseAddr is the host:port harnesses dial this replica's hub at.
// listenPort is the port the hub really listens on. With the kubernetes driver
// the chart sets it to the pod's own IP (downward API POD_IP, IMM-3454), so a
// harness always reaches the replica that launched it; empty, which only the
// local driver accepts and which has no pod IP, is 127.0.0.1 on listenPort.
// The replica registry records this value.
func HubAdvertiseAddr(cfg Config, listenPort int) string {
	if cfg.HubAdvertiseAddr != "" {
		return cfg.HubAdvertiseAddr
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort))
}

// DefaultHubListenAddr is HubListenAddrKey's default.
const DefaultHubListenAddr = ":9090"

// DefaultSessionsReposRetention is SessionsReposRetentionKey's default: a day
// keeps the workspace of a session that is picked up again the next day, and
// bounds what ended sessions hold of the agents namespace's storage quota.
const DefaultSessionsReposRetention = 24 * time.Hour

// SessionsReposEndedGrace is how long a stopped or failed session's
// repository workspace is kept before the sweep deletes it (IMM-3136): they
// ended for good, so only a short grace to look at what was left.
const SessionsReposEndedGrace = 10 * time.Minute

// Sign-up modes SignupKey accepts.
const (
	// SignupInviteOnly lets in only a subject that holds a role binding
	// (or, once invitations exist, has a pending invitation).
	SignupInviteOnly = "invite-only"
	// SignupOpen lets any Google account sign in, bound or not.
	SignupOpen = "open"
)

// Files access modes FilesAccessModeKey accepts. These are the Kubernetes
// access mode names, spelled as the API spells them.
const (
	FilesAccessModeRWX = "ReadWriteMany"
	FilesAccessModeRWO = "ReadWriteOnce"
	// DefaultFilesAccessMode is FilesAccessModeKey's default.
	DefaultFilesAccessMode = FilesAccessModeRWX
)

// Runtime drivers RuntimeDriverKey accepts.
const (
	RuntimeLocal      = "local"
	RuntimeKubernetes = "kubernetes"
)

// Config is huddle-go's own configuration: the settings declared here. The
// settings core owns (listen address, log level, Redis, database, admin,
// Google sign-in) are core's to read.
type Config struct {
	// Signup is the sign-up switch: SignupInviteOnly or SignupOpen.
	Signup string
	// FilesAccessMode is the files claim's access mode: FilesAccessModeRWX
	// or FilesAccessModeRWO.
	FilesAccessMode string
	// SessionsAccessMode is the sessions claim's access mode, the same two
	// values.
	SessionsAccessMode string
	// CredentialsKey is the base64 key provider credentials are sealed
	// with. Never log it.
	CredentialsKey string
	// VolumesEnabled turns on project volumes.
	VolumesEnabled bool
	// FilesStorageClass and SessionsStorageClass name the claims' storage
	// classes; empty means the cluster default.
	FilesStorageClass    string
	SessionsStorageClass string
	// FilesSize and SessionsSize are the claims' sizes.
	FilesSize    string
	SessionsSize string
	// RepoWorkspaceClass and RepoWorkspaceSize are the install default of a
	// session's repository workspace claim.
	RepoWorkspaceClass string
	RepoWorkspaceSize  string
	// ClaudeAuthStorageClass is the class of a Claude subscription's auth
	// volume (IMM-2956).
	ClaudeAuthStorageClass string
	// AgentsNamespace is where harness pods and project claims live; empty
	// is the API's own namespace.
	AgentsNamespace string
	// RuntimeDriver is local or kubernetes.
	RuntimeDriver string
	// KubeImageRepo is the harness image repository.
	KubeImageRepo string
	// KubeImagePrefix is the catalog images' registry path prefix; empty
	// allows none.
	KubeImagePrefix string
	// KubeImageRegistryScheme is http or https, for the registry check.
	KubeImageRegistryScheme string
	// KubeTypeImages is KubeTypeImagesKey as set, type=reference pairs
	// (read it with ParseTypeImages, which drops a bad entry). Empty names none.
	KubeTypeImages string
	// KubeHarnessCLIImage is KubeHarnessCLIImageKey: a digest-pinned image
	// under KubeImagePrefix, or empty for no injection.
	KubeHarnessCLIImage string
	// KubeHubNamespace, KubeHubPodLabels and KubeHubPort locate the hub.
	KubeHubNamespace string
	KubeHubPodLabels string
	KubeHubPort      int
	// KubeEgressProxy is the proxy's namespace:port, empty for none.
	KubeEgressProxy string
	// KubeEnv is KubeEnvKey: the huddle-go/env pod label value, or empty.
	KubeEnv string
	// KubeMemoryRequest is KubeMemoryRequestKey, or empty.
	KubeMemoryRequest string
	// KubePreferredNodes is KubePreferredNodesKey, or empty.
	KubePreferredNodes string
	// KubeRequiredNodes is KubeRequiredNodesKey, or empty.
	KubeRequiredNodes string
	// HubListenAddr is where the hub gRPC server listens.
	HubListenAddr string
	// HubAdvertiseAddr is the hub dial target given to harnesses.
	HubAdvertiseAddr string
	// KubeProviderEgress lists the provider endpoints as cidr:port.
	KubeProviderEgress string
	// KubePrivateProviderEgress lists the private provider endpoints
	// (single-host LAN blocks, e.g. the dev llama-swap gateway) as
	// cidr:port.
	KubePrivateProviderEgress string
	// KubeAPIServerEgress is the kube-apiserver endpoint as cidr:port (IMM-2763).
	KubeAPIServerEgress string
	// KubeEgressFloorCIDRs is the cluster's own ranges, as cidr,cidr.
	KubeEgressFloorCIDRs string
	// KubeStartDeadline bounds how long a harness pod may stay short of
	// Running.
	KubeStartDeadline time.Duration
	// KubeLaunchEgress turns on per-launch provider egress.
	KubeLaunchEgress bool
	// PersonalOrgBackfill runs the personal-organization backfill at startup.
	PersonalOrgBackfill bool
	// SessionsReposRetention is how long an unmounted session repository
	// workspace is kept (IMM-3136); 0 turns the sweep off.
	SessionsReposRetention time.Duration
	// KubeEgressDiscovery turns on egress discovery.
	KubeEgressDiscovery bool
	// LabClaudeImage and LabClaudeCommand are what conversations run
	// the Claude harness from (named for the lab, removed by IMM-2560): the image for the kubernetes driver, the
	// argv (space separated) for the local one.
	LabClaudeImage   string
	LabClaudeCommand string
	// PermissionTimeout is how long a permission prompt or an agent
	// question may go unanswered before it is decided for nobody.
	PermissionTimeout time.Duration
	// SessionsChildRetention is how long an ended sub-agent session is kept
	// before the sweep deletes it (IMM-3115); 0 keeps them.
	SessionsChildRetention time.Duration
	// SessionIdleRelease is how long a session may be idle before its pod is
	// released (IMM-3641); 0 never releases.
	SessionIdleRelease time.Duration
	// SessionTranscriptRetention is how long a session may go unwritten before
	// its transcript is removed (IMM-3675); 0 keeps idle transcripts.
	SessionTranscriptRetention time.Duration
	// NotificationClosedRetention, NotificationReadRetention and
	// NotificationCreatedRetention are the notification retention rules
	// (IMM-3440); 0 switches one off. NotificationRowCap is the most rows one
	// person keeps; 0 switches the cap off.
	NotificationClosedRetention, NotificationReadRetention, NotificationCreatedRetention time.Duration
	NotificationRowCap                                                                   int
	// AttachmentOrigins and AttachmentPrivateCIDRs say where attachments may be
	// fetched from (IMM-2220); server.NewAttachmentPolicy checks them.
	AttachmentOrigins      string
	AttachmentPrivateCIDRs string
	// ProviderPrivateCIDRs says which non-public networks provider base URLs
	// may point into (IMM-2259).
	ProviderPrivateCIDRs string
	// OrgProviderPrivateCIDRs is the same for organization providers (IMM-2732).
	OrgProviderPrivateCIDRs string
	// MCPOAuthCallbackURL is MCPOAuthCallbackURLKey; empty disables connecting.
	MCPOAuthCallbackURL string
	// PublicURL, InviteEmailFrom, SESRegion, SESAccessKeyID and
	// SESSecretAccessKey configure invitation email (IMM-2690), trimmed.
	// Never log the last two.
	PublicURL          string
	InviteEmailFrom    string
	SESRegion          string
	SESAccessKeyID     string
	SESSecretAccessKey string
	// EgressProxyURL is the provider egress proxy's URL; empty dials providers
	// directly. EgressProxyKey signs its tokens, trimmed. Never log it.
	EgressProxyURL string
	EgressProxyKey string
	// FilesBrokerURL is the files broker's base URL; empty disables it.
	FilesBrokerURL string
	// FilesToken is the broker's bearer token, trimmed. Never log it.
	FilesToken string
	// FilesVolumePodImage is the image of per-volume broker pods; empty
	// switches them off.
	FilesVolumePodImage string
	// FilesVolumePodMax caps live per-volume broker pods; 0 is the default.
	FilesVolumePodMax int
}

// Default returns the default configuration.
func Default() Config {
	return Config{
		InviteEmailFrom:        DefaultInviteEmailFrom,
		FilesStorageClass:      "nfs",
		FilesAccessMode:        DefaultFilesAccessMode,
		SessionsAccessMode:     DefaultFilesAccessMode,
		FilesSize:              "5Gi",
		SessionsSize:           "1Gi",
		SessionsStorageClass:   "longhorn",
		RepoWorkspaceClass:     "longhorn",
		RepoWorkspaceSize:      "10Gi",
		ClaudeAuthStorageClass: "longhorn",
		RuntimeDriver:          RuntimeLocal,
		Signup:                 SignupInviteOnly,

		KubeImageRepo:                DefaultKubeImageRepo,
		KubeImageRegistryScheme:      "http",
		HubListenAddr:                DefaultHubListenAddr,
		KubeStartDeadline:            DefaultKubeStartDeadline,
		PermissionTimeout:            DefaultPermissionTimeout,
		SessionsReposRetention:       DefaultSessionsReposRetention,
		SessionsChildRetention:       DefaultSessionsChildRetention,
		SessionIdleRelease:           DefaultSessionIdleRelease,
		SessionTranscriptRetention:   DefaultSessionTranscriptRetention,
		NotificationClosedRetention:  DefaultNotificationClosedRetention,
		NotificationReadRetention:    DefaultNotificationReadRetention,
		NotificationCreatedRetention: DefaultNotificationCreatedRetention,
		NotificationRowCap:           DefaultNotificationRowCap,
	}
}

// Set is huddle-go's settings as core resolves them. Pass Declare as
// app.Options.Settings; Load then reads the resolved values, which exist
// only once core has parsed the command line, so call it at startup and
// never inside Declare.
type Set struct {
	s *app.Settings
}

// Declared reports whether Declare has run, i.e. the command tree was built.
func (st *Set) Declared() bool { return st != nil && st.s != nil }

// Declare declares every setting in AppKeys on i. It is app.Options.Settings.
func (st *Set) Declare(i *app.Installer) error {
	d := Default()
	for _, def := range []struct{ key, val, help string }{
		{SignupKey, d.Signup, "sign-up mode: invite-only (only a user with a role binding or invitation may sign in) or open (any Google account may)"},
		{VolumesEnabledKey, strconv.FormatBool(d.VolumesEnabled), "provision a files and a sessions PersistentVolumeClaim per project; needs in-cluster credentials (true or false)"},
		{FilesStorageClassKey, d.FilesStorageClass, "storage class of a project's files claim (nfs by default, the RWX class)"},
		{FilesAccessModeKey, d.FilesAccessMode, "access mode of a project's files claim: ReadWriteMany or ReadWriteOnce"},
		{SessionsAccessModeKey, d.SessionsAccessMode, "access mode of a project's sessions claim: ReadWriteMany (default, sessions of a project can run on different nodes) or ReadWriteOnce"},
		{SessionsStorageClassKey, d.SessionsStorageClass, "storage class of a project's sessions claim; longhorn by default (a network class, not pinned to one node); must be a class in the platform's admittedStorageClasses, and empty (the cluster default) is refused at startup when volumes are enabled"},
		{FilesSizeKey, d.FilesSize, "size of a project's files claim, as a Kubernetes quantity"},
		{SessionsSizeKey, d.SessionsSize, "size of a project's sessions claim, as a Kubernetes quantity"},
		{RepoWorkspaceClassKey, d.RepoWorkspaceClass, "default storage class of a session's repository workspace claim; longhorn by default; the GitHub integration's repo_workspace_class wins when set; must be a class in the platform's admittedStorageClasses, and empty (the cluster default) is refused at startup when volumes are enabled"},
		{RepoWorkspaceSizeKey, d.RepoWorkspaceSize, "default size of a session's repository workspace claim, as a Kubernetes quantity; the GitHub integration's repo_workspace_size wins when set"},
		{ClaudeAuthStorageClassKey, d.ClaudeAuthStorageClass, "storage class of a Claude subscription's auth volume: longhorn by default (ReadWriteMany so any node mounts it; reclaim policy Delete, so deleting a subscription deletes its credential); a class that retains volumes is refused at startup"},
		{AgentsNamespaceKey, d.AgentsNamespace, "namespace harness pods and project claims run in; empty is the API's own"},
		{RuntimeDriverKey, d.RuntimeDriver, "harness runtime driver: local (a child process) or kubernetes (a pod per launch)"},
		{KubeImageRepoKey, d.KubeImageRepo, "the only image repository the kubernetes driver runs harness images from"},
		{KubeImagePrefixKey, d.KubeImagePrefix, "registry path prefix of catalog harness images, admitted as prefix, a name and an @sha256: digest; empty allows none"},
		{KubeImageRegistrySchemeKey, d.KubeImageRegistryScheme, "http or https, how the API reaches the catalog image registry to check a digest exists; the local registry is plain http"},
		{KubeTypeImagesKey, "", "the catalog images this deploy built, as type=reference,type=reference; a catalog image with a type launches the reference named for it; empty names none"},
		{KubeHarnessCLIImageKey, "", "the harness CLI image injected into every catalog image but the stock one at launch (IMM-3087, IMM-3112), prefix, a name and an @sha256: digest under the image prefix; empty injects nothing"},
		{KubeHubNamespaceKey, d.KubeHubNamespace, "namespace the hub runs in, for the harness NetworkPolicy; empty is the API's own"},
		{KubeHubPodLabelsKey, d.KubeHubPodLabels, "labels of the hub's pods as k=v,k=v, for the harness NetworkPolicy"},
		{KubeHubPortKey, strconv.Itoa(d.KubeHubPort), "TCP port of the hub, for the harness NetworkPolicy"},
		{KubeEgressProxyKey, d.KubeEgressProxy, "namespace:port of the provider egress proxy, for the harness NetworkPolicy; a launch's provider traffic then goes through it; empty keeps the provider address pins"},
		{KubeEnvKey, d.KubeEnv, "install name (for example dev or prod) set as the huddle-go/env label on harness pods, a label value; empty leaves the label off"},
		{KubeMemoryRequestKey, d.KubeMemoryRequest, "memory request of every harness container, a quantity such as 3Gi, also the floor under an image's own request; empty keeps the driver default"},
		{KubePreferredNodesKey, d.KubePreferredNodes, "preferred (never required) node affinity of harness pods as `key NotIn v1,v2` terms separated by ;, operators In, NotIn, Exists, DoesNotExist; empty sets none"},
		{KubeRequiredNodesKey, d.KubeRequiredNodes, "REQUIRED node affinity of harness pods, same `key NotIn v1,v2` syntax as the preferred one; a pod no node satisfies stays Pending; empty sets none"},
		{HubListenAddrKey, d.HubListenAddr, "where the HarnessHub gRPC server listens"},
		{HubAdvertiseAddrKey, d.HubAdvertiseAddr, "host:port harnesses dial the hub at; required with the kubernetes driver, empty is 127.0.0.1 on the listening port"},
		{KubeProviderEgressKey, d.KubeProviderEgress, "provider endpoints a harness may reach, as cidr:port,cidr:port"},
		{KubePrivateProviderEgressKey, d.KubePrivateProviderEgress, "private provider endpoints (one host each) a harness may reach, as cidr:port,cidr:port"},
		{KubeAPIServerEgressKey, d.KubeAPIServerEgress, "the kube-apiserver endpoint (one host) every harness may reach, as cidr:port; empty leaves the rule out"},
		{KubeEgressFloorCIDRsKey, d.KubeEgressFloorCIDRs, "the cluster's own IPv4 ranges (pod pool, Service range, node addresses as /32, docker bridges as 172.16.0.0/12) a custom CIDR egress rule may never open, as cidr,cidr; empty turns custom CIDR rules off"},
		{KubeStartDeadlineKey, d.KubeStartDeadline.String(), "how long a harness pod may take to reach Running, as a Go duration"},
		{SessionsReposRetentionKey, d.SessionsReposRetention.String(), "how long a session's repository workspace is kept once no pod mounts it, as a Go duration; stopped and failed sessions' go after ten minutes; 0 keeps them until the session is deleted"},
		{PersonalOrgBackfillKey, strconv.FormatBool(d.PersonalOrgBackfill), "at startup, once per environment, give every existing user a personal organization; switch on only after the path-form fix is deployed (true or false)"},
		{KubeLaunchEgressKey, strconv.FormatBool(d.KubeLaunchEgress), "allow each launch's provider addresses in its NetworkPolicy (true or false)"},
		{KubeEgressDiscoveryKey, strconv.FormatBool(d.KubeEgressDiscovery), "watch the cluster's namespaces and Services for project egress (true or false); needs the egress discovery ClusterRole"},
		{LabClaudeImageKey, d.LabClaudeImage, "image conversations run the Claude harness from with the kubernetes driver"},
		{LabClaudeCommandKey, d.LabClaudeCommand, "argv (space separated) conversations run the Claude harness with under the local driver"},
		{PermissionTimeoutKey, d.PermissionTimeout.String(), "how long a permission prompt or an agent question may go unanswered, as a Go duration"},
		{SessionIdleReleaseKey, d.SessionIdleRelease.String(), "how long a session may sit idle before its harness pod is released, as a Go duration; the session stays resumable and the next message starts a new pod; 0 never releases"},
		{SessionTranscriptRetentionKey, d.SessionTranscriptRetention.String(), "how long a session may go unwritten before its Claude transcript file is removed from the sessions volume, as a Go duration; the next launch in the project removes it; 0 keeps idle transcripts (a deleted session's go regardless)"},
		{SessionsChildRetentionKey, d.SessionsChildRetention.String(), "how long an ended (stopped or failed) sub-agent session is kept before it is deleted, as a Go duration; 0 keeps them"},
		{NotificationClosedRetentionKey, d.NotificationClosedRetention.String(), "how long after a notification is dismissed or resolved it is deleted, as a Go duration; 0 keeps them for this rule"},
		{NotificationReadRetentionKey, d.NotificationReadRetention.String(), "how long after an unresolved notification is read it is deleted, as a Go duration; 0 keeps them for this rule"},
		{NotificationCreatedRetentionKey, d.NotificationCreatedRetention.String(), "how long after it was created a notification is deleted whatever its state, as a Go duration; 0 keeps them for this rule"},
		{NotificationRowCapKey, strconv.Itoa(d.NotificationRowCap), "most notifications one person keeps (the read ones go first); 0 keeps any number"},
		{AttachmentOriginsKey, d.AttachmentOrigins, "origins message attachments may be fetched from, comma separated"},
		{AttachmentPrivateCIDRsKey, d.AttachmentPrivateCIDRs, "private networks an attachment fetch may connect into, comma separated CIDRs"},
		{ProviderPrivateCIDRsKey, d.ProviderPrivateCIDRs, "DEPRECATED (IMM-3318), read once to seed the install-admin setting, then ignored: private networks an install provider's base URL may point into, comma separated CIDRs"},
		{OrgProviderPrivateCIDRsKey, d.OrgProviderPrivateCIDRs, "DEPRECATED (IMM-3318), read once to seed the install-admin setting, then ignored: private networks an organization provider's base URL may point into, comma separated CIDRs"},
	} {
		if err := i.String(def.key, def.val, def.help); err != nil {
			return err
		}
	}
	if err := i.String(FilesBrokerURLKey, d.FilesBrokerURL, "base URL of the files broker (http or https); empty disables project files"); err != nil {
		return err
	}
	if err := i.String(FilesVolumePodImageKey, d.FilesVolumePodImage, "files broker image (repository@sha256:digest) for the per-volume broker pods the API starts to browse volumes that are not on the shared export; empty browses nfs volumes only"); err != nil {
		return err
	}
	if err := i.String(FilesVolumePodMaxKey, strconv.Itoa(d.FilesVolumePodMax), "most per-volume broker pods alive at once; equal to the platform chart's filesBroker.maxVolumePods; empty or 0 is 4"); err != nil {
		return err
	}
	if err := i.String(EgressProxyURLKey, d.EgressProxyURL, "address of the provider egress proxy (http://host:port); the API sends every provider request through it; empty dials providers directly"); err != nil {
		return err
	}
	if err := i.String(MCPOAuthCallbackURLKey, d.MCPOAuthCallbackURL, "public url of the MCP OAuth callback (https://<host>/api/v1/mcp/oauth/callback); empty disables connecting MCP servers"); err != nil {
		return err
	}
	for _, def := range []struct{ key, val, help string }{
		{PublicURLKey, d.PublicURL, "public address of this instance (https://<host>), the sign-in link in invitation emails; empty turns invitation emails off"},
		{InviteEmailFromKey, d.InviteEmailFrom, "From address of invitation emails; an address Amazon SES may send from"},
		{SESRegionKey, d.SESRegion, "AWS region of the Amazon SES account that sends invitation emails, such as us-east-1; empty turns invitation emails off"},
	} {
		if err := i.String(def.key, def.val, def.help); err != nil {
			return err
		}
	}
	if err := i.Secret(SESAccessKeyIDKey); err != nil {
		return err
	}
	if err := i.Secret(SESSecretAccessKeyKey); err != nil {
		return err
	}
	if err := i.Secret(CredentialsKeyKey); err != nil {
		return err
	}
	if err := i.Secret(FilesTokenKey); err != nil {
		return err
	}
	if err := i.Secret(EgressProxyKeyKey); err != nil {
		return err
	}
	st.s = i.Settings()
	return nil
}

// Load reads the resolved settings and refuses a combination the server
// cannot run with: a start deadline that is not positive, a permission
// timeout outside its bounds, an empty or portless hub address, an unknown
// signup mode or runtime driver, a bad boolean, duration or port, and the
// kubernetes driver without a hub advertise address. It is called before
// anything connects, so a bad configuration refuses to start.
func (st *Set) Load() (Config, error) {
	if !st.Declared() {
		return Config{}, errors.New("load config: the settings were never declared")
	}
	s := st.s
	cfg := Config{
		Signup:                    strings.ToLower(s.String(SignupKey)),
		CredentialsKey:            s.String(CredentialsKeyKey),
		FilesStorageClass:         s.String(FilesStorageClassKey),
		FilesAccessMode:           s.String(FilesAccessModeKey),
		SessionsAccessMode:        s.String(SessionsAccessModeKey),
		SessionsStorageClass:      s.String(SessionsStorageClassKey),
		FilesSize:                 s.String(FilesSizeKey),
		SessionsSize:              s.String(SessionsSizeKey),
		RepoWorkspaceClass:        strings.TrimSpace(s.String(RepoWorkspaceClassKey)),
		RepoWorkspaceSize:         strings.TrimSpace(s.String(RepoWorkspaceSizeKey)),
		ClaudeAuthStorageClass:    s.String(ClaudeAuthStorageClassKey),
		AgentsNamespace:           s.String(AgentsNamespaceKey),
		RuntimeDriver:             strings.ToLower(s.String(RuntimeDriverKey)),
		KubeImageRepo:             s.String(KubeImageRepoKey),
		KubeImagePrefix:           s.String(KubeImagePrefixKey),
		KubeImageRegistryScheme:   s.String(KubeImageRegistrySchemeKey),
		KubeTypeImages:            strings.TrimSpace(s.String(KubeTypeImagesKey)),
		KubeHarnessCLIImage:       strings.TrimSpace(s.String(KubeHarnessCLIImageKey)),
		KubeHubNamespace:          s.String(KubeHubNamespaceKey),
		KubeHubPodLabels:          s.String(KubeHubPodLabelsKey),
		KubeEgressProxy:           strings.TrimSpace(s.String(KubeEgressProxyKey)),
		KubeEnv:                   strings.TrimSpace(s.String(KubeEnvKey)),
		KubeMemoryRequest:         strings.TrimSpace(s.String(KubeMemoryRequestKey)),
		KubePreferredNodes:        strings.TrimSpace(s.String(KubePreferredNodesKey)),
		KubeRequiredNodes:         strings.TrimSpace(s.String(KubeRequiredNodesKey)),
		HubListenAddr:             s.String(HubListenAddrKey),
		HubAdvertiseAddr:          s.String(HubAdvertiseAddrKey),
		KubeProviderEgress:        s.String(KubeProviderEgressKey),
		KubePrivateProviderEgress: s.String(KubePrivateProviderEgressKey),
		KubeAPIServerEgress:       s.String(KubeAPIServerEgressKey),
		KubeEgressFloorCIDRs:      s.String(KubeEgressFloorCIDRsKey),
		LabClaudeImage:            s.String(LabClaudeImageKey),
		LabClaudeCommand:          s.String(LabClaudeCommandKey),
		AttachmentOrigins:         s.String(AttachmentOriginsKey),
		AttachmentPrivateCIDRs:    s.String(AttachmentPrivateCIDRsKey),
		ProviderPrivateCIDRs:      s.String(ProviderPrivateCIDRsKey),
		OrgProviderPrivateCIDRs:   s.String(OrgProviderPrivateCIDRsKey),
		MCPOAuthCallbackURL:       strings.TrimSpace(s.String(MCPOAuthCallbackURLKey)),
		FilesBrokerURL:            strings.TrimSpace(s.String(FilesBrokerURLKey)),
		FilesToken:                strings.TrimSpace(s.String(FilesTokenKey)),
		FilesVolumePodImage:       strings.TrimSpace(s.String(FilesVolumePodImageKey)),
		EgressProxyURL:            strings.TrimSpace(s.String(EgressProxyURLKey)),
		EgressProxyKey:            strings.TrimSpace(s.String(EgressProxyKeyKey)),
		PublicURL:                 strings.TrimRight(strings.TrimSpace(s.String(PublicURLKey)), "/"),
		InviteEmailFrom:           strings.TrimSpace(s.String(InviteEmailFromKey)),
		SESRegion:                 strings.TrimSpace(s.String(SESRegionKey)),
		SESAccessKeyID:            strings.TrimSpace(s.String(SESAccessKeyIDKey)),
		SESSecretAccessKey:        strings.TrimSpace(s.String(SESSecretAccessKeyKey)),
	}
	var err error
	if cfg.VolumesEnabled, err = parseBool(s, VolumesEnabledKey); err != nil {
		return Config{}, err
	}
	if cfg.KubeLaunchEgress, err = parseBool(s, KubeLaunchEgressKey); err != nil {
		return Config{}, err
	}
	if cfg.PersonalOrgBackfill, err = parseBool(s, PersonalOrgBackfillKey); err != nil {
		return Config{}, err
	}
	if cfg.KubeEgressDiscovery, err = parseBool(s, KubeEgressDiscoveryKey); err != nil {
		return Config{}, err
	}
	if cfg.KubeStartDeadline, err = parseDuration(s, KubeStartDeadlineKey); err != nil {
		return Config{}, err
	}
	if cfg.SessionsReposRetention, err = parseDuration(s, SessionsReposRetentionKey); err != nil {
		return Config{}, err
	}
	if cfg.PermissionTimeout, err = parseDuration(s, PermissionTimeoutKey); err != nil {
		return Config{}, err
	}
	if cfg.SessionsChildRetention, err = parseDuration(s, SessionsChildRetentionKey); err != nil {
		return Config{}, err
	}
	if cfg.SessionIdleRelease, err = parseDuration(s, SessionIdleReleaseKey); err != nil {
		return Config{}, err
	}
	if cfg.SessionTranscriptRetention, err = parseDuration(s, SessionTranscriptRetentionKey); err != nil {
		return Config{}, err
	}
	if cfg.NotificationClosedRetention, err = parseDuration(s, NotificationClosedRetentionKey); err != nil {
		return Config{}, err
	}
	if cfg.NotificationReadRetention, err = parseDuration(s, NotificationReadRetentionKey); err != nil {
		return Config{}, err
	}
	if cfg.NotificationCreatedRetention, err = parseDuration(s, NotificationCreatedRetentionKey); err != nil {
		return Config{}, err
	}
	if raw := strings.TrimSpace(s.String(NotificationRowCapKey)); raw != "" {
		if cfg.NotificationRowCap, err = strconv.Atoi(raw); err != nil || cfg.NotificationRowCap < 0 {
			return Config{}, fmt.Errorf("load config: %s %q is not a whole number", Env(NotificationRowCapKey), raw)
		}
	}
	if raw := s.String(KubeHubPortKey); raw != "" {
		if cfg.KubeHubPort, err = strconv.Atoi(raw); err != nil {
			return Config{}, fmt.Errorf("load config: %s %q is not a number", Env(KubeHubPortKey), raw)
		}
	}
	if raw := strings.TrimSpace(s.String(FilesVolumePodMaxKey)); raw != "" {
		if cfg.FilesVolumePodMax, err = strconv.Atoi(raw); err != nil || cfg.FilesVolumePodMax < 0 {
			return Config{}, fmt.Errorf("load config: %s %q is not a whole number", Env(FilesVolumePodMaxKey), raw)
		}
	}
	return cfg, cfg.validate()
}

// validate applies the cross-field rules and fills the blank mode and driver
// with their defaults.
func (cfg *Config) validate() error {
	if cfg.KubeHarnessCLIImage != "" {
		// The image is run as root-less init code in every catalog image's pod, so it
		// is pinned by digest and must come from where catalog images may.
		if err := runtime.CheckCatalogImage(cfg.KubeImagePrefix, cfg.KubeHarnessCLIImage); err != nil {
			return fmt.Errorf("load config: %s must be a digest-pinned image under %s (%s): %w", Env(KubeHarnessCLIImageKey), Env(KubeImagePrefixKey), cfg.KubeImagePrefix, err)
		}
	}
	if cfg.KubeStartDeadline <= 0 {
		return fmt.Errorf("load config: %s %s is not positive", Env(KubeStartDeadlineKey), cfg.KubeStartDeadline)
	}
	for _, r := range []struct {
		key string
		d   time.Duration
	}{{NotificationClosedRetentionKey, cfg.NotificationClosedRetention}, {NotificationReadRetentionKey, cfg.NotificationReadRetention}, {NotificationCreatedRetentionKey, cfg.NotificationCreatedRetention}} {
		if r.d < 0 {
			return fmt.Errorf("load config: %s %s is negative", Env(r.key), r.d)
		}
	}
	if cfg.PermissionTimeout < MinPermissionTimeout || cfg.PermissionTimeout >= MaxPermissionTimeout {
		return fmt.Errorf("load config: %s %s must be at least %s, so a person can answer a prompt or a question before it times out, and below %s, since an unanswered prompt holds its provider slot",
			Env(PermissionTimeoutKey), cfg.PermissionTimeout, MinPermissionTimeout, MaxPermissionTimeout)
	}
	if cfg.SessionsReposRetention < 0 {
		return fmt.Errorf("load config: %s %s is negative; 0 keeps session repository workspaces", Env(SessionsReposRetentionKey), cfg.SessionsReposRetention)
	}
	if cfg.SessionIdleRelease < 0 {
		return fmt.Errorf("load config: %s %s is negative; 0 never releases an idle session's pod", Env(SessionIdleReleaseKey), cfg.SessionIdleRelease)
	}
	if cfg.SessionTranscriptRetention < 0 {
		return fmt.Errorf("load config: %s %s is negative; 0 keeps idle transcripts", Env(SessionTranscriptRetentionKey), cfg.SessionTranscriptRetention)
	}
	if cfg.SessionsChildRetention < 0 {
		return fmt.Errorf("load config: %s %s is negative; 0 keeps ended sub-agent sessions", Env(SessionsChildRetentionKey), cfg.SessionsChildRetention)
	}
	if cfg.HubListenAddr == "" {
		return fmt.Errorf("load config: %s must not be empty", Env(HubListenAddrKey))
	}
	if cfg.HubAdvertiseAddr != "" {
		if _, port, err := net.SplitHostPort(cfg.HubAdvertiseAddr); err != nil || port == "" {
			return fmt.Errorf("load config: %s %q is not host:port", Env(HubAdvertiseAddrKey), cfg.HubAdvertiseAddr)
		}
	}
	if cfg.MCPOAuthCallbackURL != "" {
		u, err := url.Parse(cfg.MCPOAuthCallbackURL)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("load config: %s is not an http or https URL with a host and no query", Env(MCPOAuthCallbackURLKey))
		}
	}
	if cfg.PublicURL != "" {
		u, err := url.Parse(cfg.PublicURL)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("load config: %s is not an http or https URL with a host and no query", Env(PublicURLKey))
		}
	}
	if cfg.EgressProxyURL != "" {
		u, err := url.Parse(cfg.EgressProxyURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return fmt.Errorf("load config: %s is not an http or https URL with a host and no user info", Env(EgressProxyURLKey))
		}
		if len(cfg.EgressProxyKey) < MinEgressProxyKeyBytes {
			return fmt.Errorf("load config: %s is set, so %s must hold at least %d bytes", Env(EgressProxyURLKey), Env(EgressProxyKeyKey), MinEgressProxyKeyBytes)
		}
	}
	if cfg.FilesBrokerURL != "" {
		u, err := url.Parse(cfg.FilesBrokerURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("load config: %s is not an http or https URL with a host", Env(FilesBrokerURLKey))
		}
		if cfg.FilesToken != "" && len(cfg.FilesToken) < MinFilesTokenBytes {
			return fmt.Errorf("load config: %s is set, so %s must hold at least %d bytes", Env(FilesBrokerURLKey), Env(FilesTokenKey), MinFilesTokenBytes)
		}
	}
	switch cfg.KubeImageRegistryScheme {
	case "":
		cfg.KubeImageRegistryScheme = "http"
	case "http", "https":
	default:
		return fmt.Errorf("load config: %s %q is not http or https", Env(KubeImageRegistrySchemeKey), cfg.KubeImageRegistryScheme)
	}
	switch cfg.Signup {
	case "":
		cfg.Signup = SignupInviteOnly
	case SignupInviteOnly, SignupOpen:
	default:
		return fmt.Errorf("load config: %s %q is not invite-only or open", Env(SignupKey), cfg.Signup)
	}
	// IMM-3152: the platform cap refuses a sessions or repository workspace
	// claim with no class, so an empty class (the cluster default) would only
	// fail later, at claim create, with an opaque Forbidden.
	if cfg.VolumesEnabled {
		for _, c := range []struct{ key, val string }{{SessionsStorageClassKey, cfg.SessionsStorageClass}, {RepoWorkspaceClassKey, cfg.RepoWorkspaceClass}} {
			if strings.TrimSpace(c.val) == "" {
				return fmt.Errorf("load config: %s must name a storage class: the platform's admission policy refuses a claim with no class, so set a class listed in the huddle-platform chart's admittedStorageClasses (default longhorn, nfs)", Env(c.key))
			}
		}
	}
	switch cfg.FilesAccessMode {
	case "":
		cfg.FilesAccessMode = DefaultFilesAccessMode
	case FilesAccessModeRWX, FilesAccessModeRWO:
	default:
		return fmt.Errorf("load config: %s %q is not ReadWriteMany or ReadWriteOnce", Env(FilesAccessModeKey), cfg.FilesAccessMode)
	}
	switch cfg.SessionsAccessMode {
	case "":
		cfg.SessionsAccessMode = DefaultFilesAccessMode
	case FilesAccessModeRWX, FilesAccessModeRWO:
	default:
		return fmt.Errorf("load config: %s %q is not ReadWriteMany or ReadWriteOnce", Env(SessionsAccessModeKey), cfg.SessionsAccessMode)
	}
	switch cfg.RuntimeDriver {
	case "":
		cfg.RuntimeDriver = RuntimeLocal
	case RuntimeLocal, RuntimeKubernetes:
	default:
		return fmt.Errorf("load config: %s %q is not local or kubernetes", Env(RuntimeDriverKey), cfg.RuntimeDriver)
	}
	if cfg.KubeEgressDiscovery && cfg.RuntimeDriver != RuntimeKubernetes {
		// Discovery reads the cluster the harness pods run in.
		return fmt.Errorf("load config: %s needs %s to be kubernetes", Env(KubeEgressDiscoveryKey), Env(RuntimeDriverKey))
	}
	if cfg.RuntimeDriver == RuntimeKubernetes && cfg.HubAdvertiseAddr == "" {
		// A harness pod cannot reach the hub on 127.0.0.1.
		return fmt.Errorf("load config: %s must be set when %s is kubernetes", Env(HubAdvertiseAddrKey), Env(RuntimeDriverKey))
	}
	return nil
}

// Env is the environment variable of a key.
func Env(key string) string { return EnvPrefix + "_" + strings.ToUpper(key) }

func parseBool(s *app.Settings, key string) (bool, error) {
	raw := s.String(key)
	if raw == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("load config: %s %q is not true or false", Env(key), raw)
	}
	return b, nil
}

func parseDuration(s *app.Settings, key string) (time.Duration, error) {
	raw := s.String(key)
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("load config: %s %q is not a duration such as 90s or 10m", Env(key), raw)
	}
	return d, nil
}

// typeNameRE is a build type, a huddle-containers <type> folder name; the catalog's
// image_type column holds the same shape.
var typeNameRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ParseTypeImages reads type=reference,type=reference (KubeTypeImagesKey).
// Empty is no types. It never fails: the deploy renders this list, and a bad
// entry must not stop the API starting, so an entry that is malformed, has a
// bad type name or repeats a type is left out and named in problems, for the
// caller to log. The good entries are still returned.
func ParseTypeImages(v string) (types map[string]string, problems []string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, nil
	}
	out := map[string]string{}
	for _, part := range strings.Split(v, ",") {
		typ, ref, ok := strings.Cut(strings.TrimSpace(part), "=")
		typ, ref = strings.TrimSpace(typ), strings.TrimSpace(ref)
		if !ok || ref == "" || len(typ) > 32 || !typeNameRE.MatchString(typ) {
			problems = append(problems, fmt.Sprintf("%q is not type=reference with a type like coding or ops", part))
			continue
		}
		if _, dup := out[typ]; dup {
			problems = append(problems, fmt.Sprintf("type %q is named twice, the first entry is kept", typ))
			continue
		}
		out[typ] = ref
	}
	return out, problems
}
