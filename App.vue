<script setup lang="ts">
import { ref, computed, onMounted } from "vue";
import { NSwitch, NConfigProvider, darkTheme } from "naive-ui";
const tabs = [
  "监控概览",
  "网络检测",
  "断电策略",
  "关机设置",
  "事件日志",
  "系统设置",
];
const fields = {
  Normal: "正常间隔（秒）",
  Fast: "异常间隔（秒）",
  Timeout: "检测超时（秒）",
  Failures: "连续失败次数",
  Recovery: "连续恢复次数",
  Delay: "关机等待（秒）",
  Grace: "启动保护（秒）",
};
const page = ref(0),
  data = ref<any>(),
  c = ref<any>(),
  password = ref(""),
  notice = ref(""),
  dark = ref(localStorage.dark === "true"),
  simulation = ref(""),
  power = ref("尚未检查"),
  offline = ref(false);
const token = ref(sessionStorage.token || "");
const releases = "https://github.com/bidabrain/NAS-UPS-internet-detector/releases";
const latest = ref("");
async function checkUpdate() {
  latest.value = "正在查询…";
  try {
    const res = await fetch("https://api.github.com/repos/bidabrain/NAS-UPS-internet-detector/releases/latest", {signal: AbortSignal.timeout(8000)});
    if (!res.ok) throw new Error();
    const tag = (await res.json()).tag_name;
    latest.value = tag === data.value.build.version ? "已是最新正式版" : "最新正式版 " + tag;
  } catch {
    latest.value = "查询失败，请查看发布记录";
  }
}
const s = computed(() => data.value?.state);
const eta = computed(
  () => c.value.Normal + (c.value.Failures - 1) * c.value.Fast + c.value.Delay,
);
const devices = computed(() => c.value.Devices.split(/\s+/).filter(Boolean));
function toggle(n: string) {
  c.value.Devices = (
    devices.value.includes(n)
      ? devices.value.filter((x) => x !== n)
      : [...devices.value, n]
  ).join(" ");
}
function theme() {
  dark.value = !dark.value;
  localStorage.dark = dark.value;
}
function date(t: number) {
  return t
    ? new Date(t * 1000).toLocaleString("zh-CN", { hour12: false })
    : "—";
}
function reset() {
  token.value = "";
  sessionStorage.removeItem("token");
  data.value = c.value = null;
  password.value = "";
  page.value = 0;
}
async function api(op: string, payload = {}, quiet = false) {
  try {
    const r = await fetch("/api/" + op, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: "Bearer " + token.value,
      },
      body: JSON.stringify(payload),
    });
    if (r.status === 401) reset();
    if (!r.ok) {
      notice.value = await r.text();
      return;
    }
    const result = await r.json();
    if (!quiet) notice.value = "";
    return result;
  } catch {
    offline.value = true;
    notice.value = "无法连接监控服务，请检查网络";
  }
}
async function refresh() {
  if (!token.value) return;
  const response = await api("state", {}, true);
  if (response && token.value) {
    offline.value = false;
    data.value = response;
    if (!c.value) c.value = { ...response.config };
  }
}
onMounted(async () => {
  for (;;) {
    await refresh();
    await new Promise((resolve) => setTimeout(resolve, 2000));
  }
});
async function login() {
  const key = await api("login", { Password: password.value });
  if (key) {
    password.value = "";
    token.value = sessionStorage.token = key;
    await refresh();
  }
}
async function save() {
  if (c.value.IgnoreEnabled && (!c.value.IgnoreStart || !c.value.IgnoreEnd || c.value.IgnoreStart === c.value.IgnoreEnd)) {
    notice.value = "请设置不同的开始和结束时间";
    return;
  }
  if (
    c.value.Auto &&
    !c.value.Dry &&
    !confirm(
      "启用真实关机？持续断网可能导致 NAS 关机，请先确认续航时间及探测结果。",
    )
  )
    return;
  if (await api("save", { Config: c.value })) {
    notice.value = "设置已保存，将重新确认网络状态";
    await refresh();
  }
}
async function action(op: string, payload = {}) {
  const res = await api(op, payload);
  if (!res) return;
  if (op === "power") power.value = res;
  if (op === "simulate") simulation.value = res.join("\n");
  if (op === "logout" || op === "password") {
    reset();
    return;
  }
  if (op === "scan") notice.value = "已请求检测，异常期间保留确认间隔";
  await refresh();
}
</script>
<template>
  <n-config-provider :theme="dark ? darkTheme : null">
    <div class="surface" :class="{ dark }">
      <header>
        <div class="bar">
          <b><i>ϟ</i> UPS-Net-Guard</b><span></span
          ><button @click="theme">{{ dark ? "浅色" : "深色" }}</button
          ><button v-if="data" @click="action('logout')">退出</button>
        </div>
      </header>
      <main>
        <form class="panel login" v-if="!data" @submit.prevent="login">
          <small>UPS-NET-GUARD</small>
          <h1>登录监控面板</h1>
          <p>首次登录密码见容器启动日志。</p>
          <input
            type="password"
            autocomplete="current-password"
            v-model="password"
            placeholder="管理员密码"
            required
          /><button class="primary">登录</button>
          <p>{{ notice }}</p>
        </form>
        <template v-else>
          <nav>
            <button
              v-for="(tab, i) in tabs"
              :class="{ active: page === i }"
              @click="
                page = i;
                notice = '';
                password = '';
              "
            >
              {{ tab }}
            </button>
          </nav>
          <div v-if="offline" class="warn">连接中断，以下为上次获取的数据</div>
          <div v-if="notice" class="note" role="status" @click="notice = ''">
            {{ notice }} ×
          </div>
          <template v-if="page === 0">
            <section
              class="hero"
              :class="{ alert: s.Bad || offline || s.Status === '检测不可用' }"
            >
              <div>
                <small
                  >网络监控 ·
                  {{
                    data.ignoring ? "自动关机已暂停" : data.config.Auto && !data.config.Dry
                      ? "真实关机已启用"
                      : "仅模拟"
                  }}</small
                >
                <h1>{{ data.ignoring ? "每日忽略时段" : s.Status || "正在检测" }}</h1>
                <p>上次检测　{{ date(s.Last) }}</p>
              </div>
              <div v-if="data.ignoring">{{ data.config.IgnoreEnd }} 恢复探测 · {{ data.zone }}</div>
              <div v-else-if="s.Pause > data.now">暂停至 {{ date(s.Pause) }}</div>
              <div v-else-if="s.Deadline">
                剩余 {{ Math.max(0, s.Deadline - data.now) }} 秒 ·
                {{ s.Good ? "恢复确认中" : "等待复查" }}
              </div>
              <div v-else>
                连续异常　{{ s.Bad }} / {{ data.config.Failures }}
              </div>
            </section>
            <div v-if="data.ignoring" class="note">已停止网络探测并取消关机倒计时。可在「断电策略」修改每日忽略时段。</div>
            <div v-else class="tools">
              <button class="primary" @click="action('scan')">立即检测</button>
              <button
                v-for="m in [15, 30, 60]"
                @click="action('pause', { Minutes: m })"
              >
                暂停 {{ m }} 分钟</button
              ><button
                v-if="s.Pause > data.now"
                @click="action('pause', { Minutes: 0 })"
              >
                恢复监控
              </button>
            </div>
            <section v-if="!data.ignoring" class="panel">
              <h2>网络出口</h2>
              <div class="ports">
                <article v-for="p in data.report.Ports">
                  <strong>{{ p.Name }}</strong>
                  <em :class="{ bad: !p.Up }">{{
                    p.Up ? "已连接" : "已断开"
                  }}</em>
                  <p>
                    {{ p.IP || "暂无 IPv4" }} ·
                    {{ p.Selected ? "参与检测" : "已忽略" }}
                  </p>
                </article>
              </div>
              <h2>最新探测</h2>
              <div class="scroll">
                <table>
                  <thead>
                    <tr>
                      <th>接口</th>
                      <th>类型</th>
                      <th>目标</th>
                      <th>检测方式</th>
                      <th>响应</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="r in data.report.Results">
                      <td>{{ r.Device }}</td>
                      <td>{{ r.Group }}</td>
                      <td>{{ r.Target }}</td>
                      <td>{{ r.Method }}</td>
                      <td>
                        <em :class="{ bad: !r.OK }">{{
                          r.Error ? "探测错误" : r.OK ? r.MS + " ms" : "不可达"
                        }}</em>
                        <div v-if="r.Detail" style="white-space:normal;font-size:13px;color:var(--muted)">{{ r.Detail }}</div>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </section>
          </template>
          <section v-if="page === 1" class="panel">
            <h2>参与检测的接口</h2>
            <p>
              不勾选时自动选择全部有效网卡。默认策略下任一出口可上网即可阻止关机。
            </p>
            <div class="tools">
              <button
                v-for="p in data.report.Ports"
                @click="toggle(p.Name)"
                :class="{ active: devices.includes(p.Name) }"
              >
                {{ p.Name }} {{ p.IP }}</button
              ><button @click="c.Devices = ''">恢复自动</button>
            </div>
            <p>当前选择　{{ c.Devices || "自动" }}</p>
            <label
              >监听网卡和路由变化 <n-switch v-model:value="c.Watch"
            /></label>
            <label
              >网关 IPv4（留空按接口自动读取）<input v-model.trim="c.Gateway"
            /></label>
            <label>网关检测方式
              <select v-model="c.GatewayMethod">
                <option value="auto">自动（Ping + ARP）</option>
                <option value="ping">仅 Ping</option>
                <option value="arp">仅 ARP</option>
              </select>
            </label>
            <p>自动模式同时发送 Ping 和主动 ARP 请求，任一收到响应就判定网关在线。ARP 仅适用于同一二层网络内的 IPv4 网关。</p>
            <label
              >公网目标<textarea rows="5" v-model="c.Targets"></textarea>
            </label>
            <p>
              每行一个，支持 Ping 地址、TCP 地址:端口、HTTP(S) URL 和
              dns:服务器地址。
            </p>
            <label
              >局域网目标（留空关闭，有任一可达即阻止关机）<textarea
                rows="3"
                v-model="c.LAN"
              ></textarea>
            </label>
          </section>
          <section v-if="page === 2" class="panel">
            <h2>每日忽略时段</h2>
            <label>每天定时停止探测和自动关机 <n-switch v-model:value="c.IgnoreEnabled" /></label>
            <p>按容器时区 {{ data.zone }} 执行，当前时间 {{ data.clock }}。</p>
            <template v-if="c.IgnoreEnabled">
              <div class="grid">
                <label>开始时间<input type="time" v-model="c.IgnoreStart" /></label>
                <label>结束时间<input type="time" v-model="c.IgnoreEnd" /></label>
              </div>
              <p>每天 {{ c.IgnoreStart }} 停止探测，取消已有倒计时，{{ c.IgnoreStart > c.IgnoreEnd ? "次日" : "当天" }} {{ c.IgnoreEnd }} 重新检测。</p>
              <div class="warn">此期间即使真的断电也不会自动关机。请尽量缩短忽略时段。</div>
            </template>
            <hr />
            <h2>异常判定</h2>
            <select v-model="c.Mode">
              <option value="both">互联网与网关同时不可达（推荐）</option>
              <option value="internet">仅互联网不可达</option>
              <option value="gateway">仅网关不可达</option>
              <option value="any">互联网或网关任一不可达</option>
            </select>
            <div class="grid">
              <label v-for="(label, key) in fields"
                >{{ label
                }}<input type="number" min="1" v-model.number="c[key]"
              /></label>
            </div>
            <div class="warn">
              轮询触发预算约
              {{ eta }} 秒，另需预留检测、启动保护及系统关机时间。若 UPS
              仅能坚持 5 分钟，建议把正常间隔改为 30 秒。
            </div>
          </section>
          <section v-if="page === 3" class="panel">
            <h2>宿主机关机</h2>
            <label>自动关机 <n-switch v-model:value="c.Auto" /></label>
            <label>模拟模式 <n-switch v-model:value="c.Dry" /></label>
            <p>只有开启自动关机且关闭模拟模式，才会向宿主机提交关机请求。</p>
            <button @click="action('power')">检查 D-Bus 权限</button>
            {{ power }}
            <hr />
            <h2>模拟持续断电</h2>
            <p>使用已保存的配置加速演示，不影响实际监控。</p>
            <button @click="action('simulate')">运行模拟</button>
            <pre v-if="simulation">{{ simulation }}</pre>
          </section>
          <section class="panel" v-if="page === 0 || page === 4">
            <h2>事件日志</h2>
            <div
              class="row"
              v-for="ev in data.events?.slice(0, page === 0 ? 5 : 300)"
            >
              <time>{{ date(ev.Time) }}</time
              >{{ ev.Message }}
            </div>
          </section>
          <section class="panel" v-if="page === 5">
            <h2>系统信息</h2>
            <p>当前版本　{{ data.build.version }}</p>
            <p>提交版本　{{ data.build.revision.slice(0, 7) }}</p>
            <p>构建时间　{{ data.build.built === 'unknown' ? '—' : new Date(data.build.built).toLocaleString('zh-CN') }}</p>
            <p>系统架构　{{ data.build.platform }}</p>
            <div class="tools">
              <button @click="checkUpdate">检查更新</button>
              <a :href="releases" target="_blank" rel="noopener noreferrer" style="color:var(--green)">查看更新日志</a>
              {{ latest }}
            </div>
            <hr />
            <h2>管理员密码</h2>
            <input
              type="password"
              autocomplete="new-password"
              v-model="password"
              placeholder="新密码，12 至 72 字节"
            /><button @click="action('password', { Password: password })">
              修改并重新登录
            </button>
            <hr />
            <h2>事件通知</h2>
            <label
              >Webhook 地址（留空关闭）<input
                v-model.trim="c.Webhook"
                placeholder="https://"
            /></label>
            <p>
              发送 JSON 字段
              text，发送失败后自动重试。修改地址会清空待发送队列。
            </p>
          </section>
          <div class="save tools" v-if="[1, 2, 3, 5].includes(page)">
            <button class="primary" @click="save">保存全部设置</button
            ><button
              @click="
                c = { ...data.config };
                notice = '';
              "
            >
              撤销修改
            </button>
          </div>
          <footer>UPS-Net-Guard · {{ data.build.version }}</footer>
        </template>
      </main>
    </div></n-config-provider
  >
</template>
