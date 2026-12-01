<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import {
  clearOutProxySubscription,
  fetchOutProxyConfig,
  fetchOutProxyNodes,
  fetchOutProxyStatus,
  pingOutProxyNode,
  pingOutProxyNodes,
  refreshOutProxySubscription,
  saveOutProxyConfig,
  setOutProxyEnabled,
  testOutProxy,
  uploadOutProxySubscription,
  type OutProxyConfig,
  type OutProxyNode,
  type OutProxyStatus,
} from "@/api/outproxy";
import { getApiErrorMessage } from "@/api/client";
import AppButton from "@/components/base/AppButton.vue";
import AppInput from "@/components/base/AppInput.vue";
import AppSelect from "@/components/base/AppSelect.vue";
import AppStateBlock from "@/components/base/AppStateBlock.vue";
import SettingsBoolSegment from "@/components/admin/SettingsBoolSegment.vue";
import { toast } from "@/composables/useToast";

const loading = ref(false);
const saving = ref(false);
const testing = ref(false);
const refreshing = ref(false);
const uploading = ref(false);
const nodesLoading = ref(false);
const pinging = ref(false);
const pingingNode = ref("");
const onlyAlive = ref(false);
const testDetail = ref("");
const subFile = ref<File | null>(null);

const status = ref<OutProxyStatus>({
  available: false,
  running: false,
  enabled: false,
  node: "",
  proxy_url: "",
  uploaded: false,
});
const config = ref<OutProxyConfig>({
  enabled: false,
  subscription_url: "",
  selected_node: "",
  uploaded: false,
});
const nodes = ref<OutProxyNode[]>([]);

// 探测过的可用节点按延迟升序排前面，失效/未探测节点排后面，方便识别。
const sortedNodes = computed(() => {
  const rank = (n: OutProxyNode) => {
    if (n.name === "DIRECT") return 0;
    if (n.checked && n.alive && n.delay > 0) return 1;
    if (n.checked && !n.alive) return 3;
    return 2;
  };
  return [...nodes.value].sort((a, b) => {
    const ra = rank(a);
    const rb = rank(b);
    if (ra !== rb) return ra - rb;
    if (ra === 1) return a.delay - b.delay;
    return a.name.localeCompare(b.name);
  });
});

const displayedNodes = computed(() =>
  onlyAlive.value ? sortedNodes.value.filter((n) => n.name === "DIRECT" || n.alive) : sortedNodes.value,
);

const aliveCount = computed(() => nodes.value.filter((n) => n.name === "DIRECT" || n.alive).length);
const deadCount = computed(() => nodes.value.filter((n) => n.checked && !n.alive).length);

const nodeOptions = computed(() => [
  { value: "", label: "自动（延迟最低的可用节点）" },
  ...sortedNodes.value.map((n) => ({
    value: n.name,
    label:
      n.name === "DIRECT"
        ? "直连 DIRECT（不走代理）"
        : n.checked && !n.alive
          ? `${n.name} · 探测失败`
          : n.delay > 0
            ? `${n.name} · ${n.delay}ms`
            : n.name,
  })),
]);

const hasSubscription = computed(() => Boolean(config.value.subscription_url) || config.value.uploaded);

const statusText = computed(() => {
  if (!status.value.available) return "当前平台未内置代理内核";
  if (!status.value.running) return "代理内核未运行";
  if (!status.value.enabled) return "已关闭（走服务器直连）";
  return `已启用 · 节点 ${config.value.selected_node || "自动"}`;
});

async function load() {
  loading.value = true;
  try {
    const [s, c] = await Promise.all([fetchOutProxyStatus(), fetchOutProxyConfig()]);
    status.value = s;
    config.value = c;
    if (c.subscription_url || c.uploaded) await loadNodes();
  } catch (e) {
    toast.error(getApiErrorMessage(e, "加载代理配置失败"));
  } finally {
    loading.value = false;
  }
}

async function loadNodes() {
  nodesLoading.value = true;
  try {
    const res = await fetchOutProxyNodes();
    nodes.value = res.nodes || [];
  } catch (e) {
    nodes.value = [];
  } finally {
    nodesLoading.value = false;
  }
}

async function save() {
  saving.value = true;
  try {
    const res = await saveOutProxyConfig(config.value);
    status.value = res.status;
    config.value = res.config;
    toast.success("代理配置已保存");
    if (config.value.subscription_url) await loadNodes();
    else nodes.value = [];
  } catch (e) {
    toast.error(getApiErrorMessage(e, "保存代理配置失败"));
  } finally {
    saving.value = false;
  }
}

async function toggle(enabled: boolean) {
  try {
    status.value = await setOutProxyEnabled(enabled);
    config.value.enabled = enabled;
    toast.success(enabled ? "代理已开启" : "代理已关闭，恢复直连");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "切换代理失败"));
  }
}

async function test() {
  testing.value = true;
  testDetail.value = "";
  try {
    const res = await testOutProxy();
    testDetail.value = res.detail || "";
    if (res.ok) toast.success("代理出口可用");
    else toast.error("代理出口不可用：" + (res.detail || "未知错误"));
  } catch (e) {
    toast.error(getApiErrorMessage(e, "测试失败"));
  } finally {
    testing.value = false;
  }
}

async function refresh() {
  refreshing.value = true;
  try {
    await refreshOutProxySubscription();
    await loadNodes();
    toast.success("订阅已刷新");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "刷新订阅失败"));
  } finally {
    refreshing.value = false;
  }
}

async function pingAll() {
  pinging.value = true;
  try {
    const res = await pingOutProxyNodes();
    nodes.value = res.nodes || [];
    toast.success(`探测完成：${res.alive} 个可用 / ${res.checked} 个已检测`);
  } catch (e) {
    toast.error(getApiErrorMessage(e, "探测节点失败"));
  } finally {
    pinging.value = false;
  }
}

async function pingOne(name: string) {
  pingingNode.value = name;
  try {
    const res = await pingOutProxyNode(name);
    const target = nodes.value.find((n) => n.name === name);
    if (target) {
      target.delay = res.delay;
      target.alive = res.alive;
      target.checked = true;
    }
    toast.success(res.alive ? `${name}：${res.delay}ms` : `${name}：探测失败`);
  } catch (e) {
    toast.error(getApiErrorMessage(e, `探测 ${name} 失败`));
  } finally {
    pingingNode.value = "";
  }
}

async function uploadSubscription() {
  const file = subFile.value;
  if (!file) {
    toast.error("请先选择从本机下载的订阅文件");
    return;
  }
  uploading.value = true;
  try {
    const content = await file.text();
    const res = await uploadOutProxySubscription(content);
    config.value = res.config;
    status.value = res.status;
    await loadNodes();
    toast.success(`已上传 ${res.count} 个节点，节点已固化到服务器`);
  } catch (e) {
    toast.error(getApiErrorMessage(e, "上传订阅内容失败"));
  } finally {
    uploading.value = false;
  }
}

async function clearSubscription() {
  uploading.value = true;
  try {
    const res = await clearOutProxySubscription();
    config.value = res.config;
    status.value = res.status;
    nodes.value = [];
    toast.success("已清除上传内容");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "清除订阅内容失败"));
  } finally {
    uploading.value = false;
  }
}

onMounted(load);
</script>

<template>
  <div class="outproxy">
    <AppStateBlock v-if="loading" loading message="加载中..." />

    <template v-else>
      <section class="card">
        <header class="card__head">
          <div>
            <h2 class="card__title">出站代理</h2>
            <p class="card__sub">刮削、元数据与封面下载可经代理出站；换电脑无需重新配置。</p>
          </div>
          <span class="badge" :class="status.enabled && status.running ? 'badge--on' : 'badge--off'">
            {{ statusText }}
          </span>
        </header>

        <div class="row">
          <div class="row__info">
            <div class="row__label">启用代理</div>
            <div class="row__hint">关闭后所有刮削请求走服务器自身网络</div>
          </div>
          <div class="row__control">
            <SettingsBoolSegment
              :model-value="status.enabled"
              label=""
              @update:model-value="toggle"
            />
          </div>
        </div>

        <div class="row">
          <div class="row__info">
            <div class="row__label">订阅地址</div>
            <div class="row__hint">
              Clash / mihomo 格式订阅 URL；若订阅站用 Cloudflare 拦截服务器 IP，请改用下方上传方式
            </div>
          </div>
          <div class="row__control row__control--wide">
            <AppInput
              v-model="config.subscription_url"
              placeholder="https://example.com/subscribe?token=..."
              ignore-autofill
            />
          </div>
        </div>

        <div class="row">
          <div class="row__info">
            <div class="row__label">上传订阅内容</div>
            <div class="row__hint">
              在能打开订阅的电脑上下载订阅 YAML，上传后节点固化在服务器；以后刮削不再依赖本机。
              <template v-if="config.uploaded">当前已使用上传内容，优先于上面的 URL。</template>
            </div>
          </div>
          <div class="row__control row__control--file">
            <input
              class="file-input"
              type="file"
              accept=".yaml,.yml,.txt"
              @change="subFile = ($event.target as HTMLInputElement).files?.[0] || null"
            />
            <div class="file-actions">
              <AppButton variant="secondary" :disabled="uploading || !subFile" @click="uploadSubscription">
                {{ uploading ? "上传中..." : "上传订阅文件" }}
              </AppButton>
              <AppButton
                v-if="config.uploaded"
                variant="secondary"
                :disabled="uploading"
                @click="clearSubscription"
              >
                清除已上传
              </AppButton>
            </div>
          </div>
        </div>

        <div class="row">
          <div class="row__info">
            <div class="row__label">使用节点</div>
            <div class="row__hint">切换节点即时生效；点「Ping 全部节点」可测出哪些节点实际可用</div>
          </div>
          <div class="row__control">
            <AppSelect v-model="config.selected_node" :options="nodeOptions" :disabled="nodesLoading" />
          </div>
        </div>

        <div class="actions">
          <AppButton variant="primary" :disabled="saving" @click="save">保存配置</AppButton>
          <AppButton variant="secondary" :disabled="refreshing || !hasSubscription" @click="refresh">
            {{ refreshing ? "刷新中..." : "刷新订阅" }}
          </AppButton>
          <AppButton
            variant="secondary"
            :disabled="pinging || !hasSubscription || !status.running"
            @click="pingAll"
          >
            {{ pinging ? "探测中..." : "Ping 全部节点" }}
          </AppButton>
          <AppButton variant="secondary" :disabled="testing || !status.running" @click="test">
            {{ testing ? "测试中..." : "测试出口" }}
          </AppButton>
        </div>

        <p v-if="testDetail" class="detail">测试结果：{{ testDetail }}</p>
        <p v-if="status.proxy_url" class="detail detail--muted">内核本地端口：{{ status.proxy_url }}</p>

        <div v-if="nodes.length" class="nodes">
          <div class="nodes__bar">
            <div class="nodes__title">
              节点探测：{{ aliveCount }} 可用 / {{ nodes.length }} 总计
              <span v-if="deadCount" class="nodes__dead">（{{ deadCount }} 个失效）</span>
            </div>
            <label class="nodes__filter">
              <input v-model="onlyAlive" type="checkbox" />
              只看可用
            </label>
          </div>
          <div class="nodes__list">
            <span
              v-for="n in displayedNodes"
              :key="n.name"
              class="node-chip"
              :class="{
                'node-chip--alive': n.name !== 'DIRECT' && n.checked && n.alive,
                'node-chip--dead': n.name !== 'DIRECT' && n.checked && !n.alive,
              }"
            >
              <span class="node-chip__name">{{ n.name }}</span>
              <span v-if="n.name === 'DIRECT'" class="node-chip__meta">直连</span>
              <span v-else-if="n.checked && n.alive" class="node-chip__meta">{{ n.delay }}ms</span>
              <span v-else-if="n.checked" class="node-chip__meta">失效</span>
              <span v-else class="node-chip__meta">未探测</span>
              <button
                v-if="n.name !== 'DIRECT'"
                class="node-chip__ping"
                :disabled="pingingNode === n.name"
                :title="`重新探测 ${n.name}`"
                @click="pingOne(n.name)"
              >
                {{ pingingNode === n.name ? "..." : "Ping" }}
              </button>
            </span>
          </div>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.outproxy {
  max-width: 900px;
}
.card {
  background: var(--color-background-secondary);
  border: 1px solid var(--color-border-tertiary);
  border-radius: var(--border-radius-lg);
  padding: 20px 24px;
}
.card__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 20px;
}
.card__title {
  font-size: 15px;
  font-weight: 500;
  color: var(--color-text-primary);
  margin: 0 0 6px;
}
.card__sub {
  font-size: 13px;
  color: var(--color-text-secondary);
  margin: 0;
  line-height: 1.6;
}
.badge {
  font-size: 12px;
  padding: 4px 10px;
  border-radius: 999px;
  white-space: nowrap;
}
.badge--on {
  background: var(--color-background-success);
  color: var(--color-text-success);
}
.badge--off {
  background: var(--color-background-tertiary);
  color: var(--color-text-secondary);
}
.row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  padding: 14px 0;
  border-top: 1px solid var(--color-border-tertiary);
}
.row__label {
  font-size: 13px;
  font-weight: 500;
  color: var(--color-text-primary);
}
.row__hint {
  font-size: 12px;
  color: var(--color-text-tertiary);
  margin-top: 4px;
}
.row__control {
  flex: 0 0 auto;
}
.row__control--wide {
  flex: 1 1 420px;
  max-width: 480px;
}
.row__control--file {
  flex: 1 1 420px;
  max-width: 480px;
}
.file-input {
  width: 100%;
  font-size: 12px;
  color: var(--color-text-secondary);
}
.file-actions {
  display: flex;
  gap: 8px;
  margin-top: 8px;
}
.actions {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 18px;
  padding-top: 18px;
  border-top: 1px solid var(--color-border-tertiary);
}
.detail {
  font-size: 12px;
  color: var(--color-text-success);
  margin: 12px 0 0;
}
.detail--muted {
  color: var(--color-text-tertiary);
}
.nodes {
  margin-top: 18px;
  padding-top: 16px;
  border-top: 1px solid var(--color-border-tertiary);
}
.nodes__bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
}
.nodes__title {
  font-size: 13px;
  font-weight: 500;
  color: var(--color-text-primary);
}
.nodes__dead {
  color: var(--color-text-danger, #d93025);
  font-weight: 400;
}
.nodes__filter {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--color-text-secondary);
  cursor: pointer;
}
.nodes__list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.node-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  padding: 4px 8px;
  border-radius: 6px;
  background: var(--color-background-tertiary);
  color: var(--color-text-secondary);
}
.node-chip--alive {
  background: var(--color-background-success);
  color: var(--color-text-success);
}
.node-chip--dead {
  background: var(--color-background-danger, rgba(217, 48, 37, 0.12));
  color: var(--color-text-danger, #d93025);
}
.node-chip__meta {
  opacity: 0.75;
  font-size: 11px;
}
.node-chip__ping {
  border: none;
  background: transparent;
  color: inherit;
  font-size: 11px;
  cursor: pointer;
  padding: 0 2px;
  text-decoration: underline;
  opacity: 0.8;
}
.node-chip__ping:disabled {
  opacity: 0.4;
  cursor: default;
}
</style>
