# Built-in kagent and Agent Substrate tools

kagent's Helm chart installs two MCP servers that any agent on this cluster can
be given: **`kagent-api`** (Agent Substrate: sandboxes, sessions, checkpoints)
and **`kagent-tool-server`** (Kubernetes and its ecosystem). This page lists
every tool they expose, from `status.discoveredTools` on the live
RemoteMCPServers (2026-11-14, kagent v1.0.0-alpha17-76). Regenerate it the same
way when kagent is upgraded:

```bash
ssh k3s 'kubectl -n kagent get remotemcpservers.api.kagent.dev kagent-api kagent-tool-server -o json'
```

"Changes state" is inferred from the tool's name (create, delete, apply, patch,
scale, install, shell, …). Read the description before trusting it.

## Giving an agent these tools

| | `kagent-api` (Substrate) | `kagent-tool-server` (Kubernetes) |
|---|---|---|
| Endpoint | `http://kagent-controller.kagent.svc.cluster.local:8083/mcp` | `http://kagent-tools.kagent.svc.cluster.local:8084/mcp` |
| Runs as | the kagent controller (insecure auth: full kagent API) | ServiceAccount `kagent-tools`, bound to **cluster-admin** |
| Attach | AgentTemplate `tools: [{mcp: {server: {kind: RemoteMCPServer, name: kagent-api}}}]`; roster `tools: [kagent-api]` | same, with `name: kagent-tool-server` (not in the roster's allow-list on purpose) |
| Egress | `kagent-api-egress` (controller only) | `kagent-mcp-egress` (also opens the controller) |
| In use by | claude, pi-go | pi-go |

How the network path works, and why a BYO harness needs the egress policy: see
ARCHITECTURE.md §3a.

- **Neither server checks who's calling.** Anything that can reach the port can use every tool. Grant `kagent-mcp-egress` only to agents that should be able to administer the cluster.
- **Narrowing to read-only tools:** list them in the binding (`tools: [k8s_get_resources, …]`). The managed and Codex harnesses enforce that list; Claude Code exposes the whole server.

## `kagent-api`: Agent Substrate sandboxes and sessions

A sandbox is a separate Substrate actor created from a **SandboxTemplate** (an
image plus egress). Its entrypoint is replaced by kagent's sandbox guest, which
offers process and file APIs, with `/data/workspace` as the working directory.

- **Templates here:** `skills` (pi-bot: Python 3.13, pip, git, curl, wget; GitHub, developer downloads and PyPI/npm egress; `deploy/sandbox-skills.yaml`) and `mcp-desktop` (desktop with Chromium; deployed separately).
- **Prerequisite:** kagent's `sandboxes.guestImage` must be digest-pinned (AGENTS.md §4.2).
- **Network:** `create_sandbox`'s own description says "No network egress is currently allowed". That is out of date: a sandbox gets the template's `egressPolicyRefs`, and the `skills` template reaches PyPI, dl.k8s.io and get.helm.sh (verified). HTTPS goes through the inspecting gateway, whose CA is in `$SSL_CERT_FILE`. pip, curl, git and requests use it; wget needs `--ca-certificate="$SSL_CERT_FILE"`.
- **Process state:** after a command finishes, its state may read `RUNNING` for a short while. Poll until `EXITED`.


| Tool | Changes state | What it does |
|---|---|---|
| `create_sandbox` | yes | Create a temporary workspace from a prepared SandboxTemplate. |
| `create_session_checkpoint` | yes | Create a checkpoint at a Session turn boundary |
| `delete_sandbox` | yes | Delete a workspace and its files after retrieving needed artifacts. |
| `fork_session` | yes | Create a Session from a checkpoint |
| `get_sandbox` |  | Inspect state, operation, failure, and expiration. |
| `get_sandbox_process` |  | Inspect process state. |
| `invoke_session` |  | Invoke a Session through the public A2A gateway |
| `kill_sandbox_process` | yes | Send SIGKILL to a sandbox process; use get_sandbox_process for its exit |
| `list_sandbox_templates` |  | Discover SandboxTemplate namespace/name references visible to you. |
| `list_sandboxes` |  | List your temporary workspaces |
| `list_session_checkpoints` |  | List checkpoints for a Session |
| `list_sessions` |  | List ready Sessions visible to the caller |
| `read_sandbox_file` |  | Read a file. |
| `read_sandbox_outputs` |  | Read currently available stdout/stderr as base64, up to 1 MiB combined. |
| `resume_sandbox` | yes | Resume a workspace; previous guest process handles are no longer valid |
| `start_sandbox_process` | yes | Start once and retain process_id. |
| `suspend_sandbox` | yes | Suspend a workspace; running commands and transfers may be interrupted |
| `write_sandbox_file` | yes | Replace a file with decoded base64 data, up to 1 MiB. |


## `kagent-tool-server`: Kubernetes and ecosystem tools

These run with the `kagent-tools` ServiceAccount (**cluster-admin**), so every
"changes state" tool below can change anything in the cluster. `shell` runs
commands in the tool server's own pod.


### Kubernetes (23)

| Tool | Changes state | What it does |
|---|---|---|
| `k8s_annotate_resource` | yes | Add or update annotations on a Kubernetes resource |
| `k8s_apply_manifest` | yes | Apply a YAML manifest to the Kubernetes cluster |
| `k8s_check_service_connectivity` | yes | Check connectivity to a service using a temporary curl pod |
| `k8s_create_resource` | yes | Create a Kubernetes resource from YAML content |
| `k8s_create_resource_from_url` | yes | Create a Kubernetes resource from a URL pointing to a YAML manifest |
| `k8s_delete_resource` | yes | Delete a Kubernetes resource |
| `k8s_describe_resource` |  | Describe a Kubernetes resource in detail |
| `k8s_execute_command` | yes | Execute a command in a Kubernetes pod |
| `k8s_generate_resource` |  | Generate a Kubernetes resource YAML from a description. |
| `k8s_get_available_api_resources` |  | Get available Kubernetes API resources |
| `k8s_get_cluster_configuration` |  | Get cluster configuration details |
| `k8s_get_events` |  | Get events from a Kubernetes namespace |
| `k8s_get_pod_logs` |  | Get logs from a Kubernetes pod |
| `k8s_get_resource_yaml` |  | Get the YAML representation of a Kubernetes resource |
| `k8s_get_resources` |  | List Kubernetes resources with kubectl. |
| `k8s_label_resource` | yes | Add or update labels on a Kubernetes resource |
| `k8s_patch_resource` | yes | Patch a Kubernetes resource. |
| `k8s_patch_status` | yes | Patch the status of a Kubernetes resource |
| `k8s_remove_annotation` | yes | Remove an annotation from a Kubernetes resource |
| `k8s_remove_label` | yes | Remove a label from a Kubernetes resource |
| `k8s_rollout` | yes | Perform rollout operations on Kubernetes resources (history, pause, restart, resume, status, undo) |
| `k8s_scale` | yes | Scale a Kubernetes deployment |
| `k8s_wait` |  | Wait for a condition on Kubernetes resources (kubectl wait). |

### Helm (6)

| Tool | Changes state | What it does |
|---|---|---|
| `helm_get_release` |  | Get extended information about a Helm release |
| `helm_list_releases` |  | List Helm releases in a namespace |
| `helm_repo_add` | yes | Add a Helm repository |
| `helm_repo_update` | yes | Update information of available charts locally from chart repositories |
| `helm_uninstall` | yes | Uninstall a Helm release |
| `helm_upgrade` | yes | Upgrade or install a Helm release |

### Prometheus (5)

| Tool | Changes state | What it does |
|---|---|---|
| `prometheus_label_names_tool` |  | Get all available labels from Prometheus |
| `prometheus_promql_tool` |  | Generate a PromQL query |
| `prometheus_query_range_tool` |  | Execute a PromQL range query against Prometheus |
| `prometheus_query_tool` |  | Execute a PromQL query against Prometheus |
| `prometheus_targets_tool` |  | Get all Prometheus targets and their status |

### Kubescape (10)

| Tool | Changes state | What it does |
|---|---|---|
| `kubescape_check_health` |  | Check if Kubescape operator is installed and operational. |
| `kubescape_get_application_profile` |  | Get detailed runtime behavior profile for a specific workload. |
| `kubescape_get_configuration_scan` |  | Get detailed configuration security scan results for a specific workload, including failed controls and remediation guidance. |
| `kubescape_get_network_neighborhood` |  | Get detailed network connections for a specific workload. |
| `kubescape_get_vulnerability_details` |  | Get detailed information about a specific CVE in a vulnerability manifest, including affected packages and fix information. |
| `kubescape_list_application_profiles` |  | List ApplicationProfiles showing runtime behavior of workloads. |
| `kubescape_list_configuration_scans` |  | List configuration security scan results from Kubescape operator. |
| `kubescape_list_network_neighborhoods` |  | List NetworkNeighborhoods showing actual network communication patterns of workloads. |
| `kubescape_list_vulnerabilities` |  | List all CVEs/vulnerabilities found in a specific vulnerability manifest. |
| `kubescape_list_vulnerability_manifests` |  | List vulnerability manifests from Kubescape operator, at image or workload level. |

### Istio (13)

| Tool | Changes state | What it does |
|---|---|---|
| `istio_analyze_cluster_configuration` |  | Analyze Istio cluster configuration for issues |
| `istio_apply_waypoint` | yes | Apply a waypoint resource to the cluster |
| `istio_delete_waypoint` | yes | Delete a waypoint resource from the cluster |
| `istio_generate_manifest` |  | Generate Istio manifest for a given profile |
| `istio_generate_waypoint` |  | Generate a waypoint resource YAML |
| `istio_install_istio` | yes | Install Istio with a specified configuration profile |
| `istio_list_waypoints` |  | List all waypoints in the mesh |
| `istio_proxy_config` |  | Get specific proxy configuration for a single pod |
| `istio_proxy_status` |  | Get Envoy proxy status for pods, retrieves last sent and acknowledged xDS sync from Istiod to each Envoy in the mesh |
| `istio_remote_clusters` |  | List remote clusters registered with Istio |
| `istio_version` |  | Get Istio version information |
| `istio_waypoint_status` |  | Get the status of a waypoint resource |
| `istio_ztunnel_config` |  | Get the ztunnel configuration for a namespace |

### Cilium (58)

| Tool | Changes state | What it does |
|---|---|---|
| `cilium_connect_to_remote_cluster` | yes | Connect to a remote cluster for cluster mesh |
| `cilium_delete_key_from_kv_store` | yes | Delete a key from the kvstore for the cluster |
| `cilium_delete_pcap_recorder` | yes | Delete a PCAP recorder for the cluster |
| `cilium_delete_policy_rules` | yes | Delete policy rules for the cluster |
| `cilium_delete_service` | yes | Delete a service from the cluster |
| `cilium_delete_xdp_cidr_filters` | yes | Delete XDP CIDR filters for the cluster |
| `cilium_disconnect_endpoint` | yes | Disconnect an endpoint from the network |
| `cilium_disconnect_remote_cluster` | yes | Disconnect from a remote cluster |
| `cilium_display_encryption_state` |  | Display the encryption state for the cluster |
| `cilium_display_policy_node_information` |  | Display policy node information for the cluster |
| `cilium_display_selectors` |  | Display selectors for the cluster |
| `cilium_flush_ipsec_state` | yes | Flush the IPsec state for the cluster |
| `cilium_fqdn_cache` |  | Manage the FQDN cache for the cluster |
| `cilium_get_bpf_map` |  | Get BPF map for the cluster |
| `cilium_get_daemon_status` |  | Get the status of the Cilium daemon for the cluster |
| `cilium_get_endpoint_details` |  | List the details of an endpoint in the cluster |
| `cilium_get_endpoint_health` |  | Get the health of an endpoint in the cluster |
| `cilium_get_endpoint_logs` |  | Get the logs of an endpoint in the cluster |
| `cilium_get_endpoints_list` |  | Get the list of all endpoints in the cluster |
| `cilium_get_identity_details` |  | Get the details of an identity in the cluster |
| `cilium_get_kv_store_key` |  | Get a key from the kvstore for the cluster |
| `cilium_get_pcap_recorder` |  | Get a PCAP recorder for the cluster |
| `cilium_get_service_information` |  | Get information about a service in the cluster |
| `cilium_install_cilium` | yes | Install Cilium on the cluster |
| `cilium_list_bgp_peers` |  | List BGP peers |
| `cilium_list_bgp_routes` |  | List BGP routes |
| `cilium_list_bpf_map_events` |  | List BPF map events for the cluster |
| `cilium_list_bpf_maps` |  | List BPF maps for the cluster |
| `cilium_list_cluster_nodes` |  | List cluster nodes for the cluster |
| `cilium_list_envoy_config` |  | List the Envoy configuration for a resource in the cluster |
| `cilium_list_identities` |  | List all identities in the cluster |
| `cilium_list_ip_addresses` |  | List the IP addresses for the cluster |
| `cilium_list_local_redirect_policies` |  | List local redirect policies for the cluster |
| `cilium_list_metrics` |  | List metrics for the cluster |
| `cilium_list_node_ids` |  | List node IDs for the cluster |
| `cilium_list_pcap_recorders` |  | List PCAP recorders for the cluster |
| `cilium_list_services` |  | List services for the cluster |
| `cilium_list_xdp_cidr_filters` |  | List XDP CIDR filters for the cluster |
| `cilium_manage_endpoint_config` | yes | Manage the configuration of an endpoint in the cluster |
| `cilium_manage_endpoint_labels` | yes | Manage the labels (add or delete) of an endpoint in the cluster |
| `cilium_request_debugging_information` |  | Request debugging information for the cluster |
| `cilium_set_kv_store_key` | yes | Set a key in the kvstore for the cluster |
| `cilium_show_cluster_mesh_status` |  | Show cluster mesh status |
| `cilium_show_configuration_options` |  | Show Cilium configuration options |
| `cilium_show_dns_names` |  | Show the DNS names for the cluster |
| `cilium_show_features_status` |  | Show Cilium features status |
| `cilium_show_ip_cache_information` |  | Show the IP cache information for the cluster |
| `cilium_show_load_information` |  | Show load information for the cluster |
| `cilium_status_and_version` |  | Get the status and version of Cilium installation |
| `cilium_toggle_cluster_mesh` | yes | Enable or disable cluster mesh |
| `cilium_toggle_configuration_option` | yes | Toggle a Cilium configuration option |
| `cilium_toggle_hubble` | yes | Enable or disable Hubble |
| `cilium_uninstall_cilium` | yes | Uninstall Cilium from the cluster |
| `cilium_update_pcap_recorder` | yes | Update a PCAP recorder for the cluster |
| `cilium_update_service` | yes | Update a service in the cluster |
| `cilium_update_xdp_cidr_filters` | yes | Update XDP CIDR filters for the cluster |
| `cilium_upgrade_cilium` | yes | Upgrade Cilium on the cluster |
| `cilium_validate_cilium_network_policies` |  | Validate Cilium network policies for the cluster |

### Argo Rollouts (8)

| Tool | Changes state | What it does |
|---|---|---|
| `argo_check_plugin_logs` |  | Check the logs of the Argo Rollouts Gateway API plugin |
| `argo_pause_rollout` | yes | Pause a rollout |
| `argo_promote_rollout` | yes | Promote a paused rollout to the next step |
| `argo_rollouts_list` | yes | List rollouts or experiments |
| `argo_set_rollout_image` | yes | Set the image of a rollout |
| `argo_verify_argo_rollouts_controller_install` | yes | Verify that the Argo Rollouts controller is installed and running |
| `argo_verify_gateway_plugin` |  | Verify the installation status of the Argo Rollouts Gateway API plugin |
| `argo_verify_kubectl_plugin_install` | yes | Verify that the kubectl Argo Rollouts plugin is installed |

### Shell (1)

| Tool | Changes state | What it does |
|---|---|---|
| `shell` | yes | Execute shell commands |

### Time (1)

| Tool | Changes state | What it does |
|---|---|---|
| `datetime_get_current_time` |  | Returns the current date and time in ISO 8601 format. |

### MCP (1)

| Tool | Changes state | What it does |
|---|---|---|
| `mcp_inspect` |  | Echo input and return all HTTP headers received with the MCP request for debugging. |


## Other MCP servers on the cluster

**`mcp-desktop` (the agent computer)** is a shared Chromium desktop with 67
tools: windows, mouse and keyboard, accessibility tree, and `browser_*` for
pages. claude, codex and pi-go use it. People open it at
`https://agent-computer.example.ts.net/#token=<token>`. See AGENTS.md for
the token and the `--grant existing-profile` setting the browser tools need.

The others aren't built in; they're listed for completeness: `tavily-mcp`, `exa-mcp`
(web search), `github-mcp` and its read-only variants (GitHub through Copilot
MCP), `linear-mcp`, and `mcp-desktop` (67 tools for a shared Chromium desktop,
behind a bearer token in Secret `mcp-desktop-auth`; no agent uses it yet).
