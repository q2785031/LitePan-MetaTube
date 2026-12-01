import { http } from "./client";

export interface OutProxyConfig {
  enabled: boolean;
  subscription_url: string;
  selected_node: string;
  uploaded: boolean;
}

export interface OutProxyStatus {
  available: boolean;
  running: boolean;
  enabled: boolean;
  node: string;
  proxy_url: string;
  uploaded: boolean;
}

export interface OutProxyNode {
  name: string;
  type: string;
  delay: number;
  alive: boolean;
  checked: boolean;
}

export function fetchOutProxyStatus() {
  return http.get<OutProxyStatus>("/admin/outproxy/status");
}

export function fetchOutProxyConfig() {
  return http.get<OutProxyConfig>("/admin/outproxy/config");
}

export function saveOutProxyConfig(config: OutProxyConfig) {
  return http.put<{ config: OutProxyConfig; status: OutProxyStatus }>("/admin/outproxy/config", config);
}

export function fetchOutProxyNodes() {
  return http.get<{ nodes: OutProxyNode[] }>("/admin/outproxy/nodes");
}

export function pingOutProxyNodes() {
  return http.post<{ nodes: OutProxyNode[]; alive: number; checked: number }>(
    "/admin/outproxy/ping",
    {},
  );
}

export function pingOutProxyNode(name: string) {
  return http.post<{ name: string; delay: number; alive: boolean }>("/admin/outproxy/ping-node", {
    name,
  });
}

export function setOutProxyEnabled(enabled: boolean) {
  return http.post<OutProxyStatus>("/admin/outproxy/enable", { enabled });
}

export function testOutProxy() {
  return http.post<{ ok: boolean; detail: string }>("/admin/outproxy/test", {});
}

export function refreshOutProxySubscription() {
  return http.post<{ ok: boolean }>("/admin/outproxy/refresh", {});
}

export function uploadOutProxySubscription(content: string) {
  return http.post<{
    ok: boolean;
    count: number;
    config: OutProxyConfig;
    status: OutProxyStatus;
  }>("/admin/outproxy/subscription", { content });
}

export function clearOutProxySubscription() {
  return http.post<{ ok: boolean; config: OutProxyConfig; status: OutProxyStatus }>(
    "/admin/outproxy/clear-subscription",
    {},
  );
}
