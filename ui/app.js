const $ = (id) => document.getElementById(id);
const labels = {
  off: "關閉",
  starting: "準備中",
  ready: "等待連線",
  failed: "失敗",
  connecting: "連線中",
  pending: "等待核准",
  connected: "通道已連線",
  unknown: "路徑未知",
  derp: "DERP 中繼",
  direct: "直連",
};
let token = "",
  previous = "",
  invitationMode = "",
  expires = 0,
  refreshing = false;

async function api(path, body, method = body ? "POST" : "GET") {
  const res = await fetch("/v1/" + path, {
    method,
    headers: {
      "Content-Type": "application/json",
      Authorization: "Bearer " + token,
    },
    body: JSON.stringify(body),
    credentials: "omit",
    redirect: "error",
  });
  if (res.status === 204) return;
  const value = await res.json();
  if (!res.ok) throw new Error(`${value.code}：${value.message}`);
  return value;
}
function action(element, fn) {
  const form = element instanceof HTMLFormElement;
  element.addEventListener(form ? "submit" : "click", async (event) => {
    event.preventDefault();
    const button = form ? event.submitter : element;
    button.disabled = true;
    $("notice").textContent = "";
    try {
      await fn();
      if (token) await refresh();
    } catch (error) {
      $("notice").textContent = error.message;
    } finally {
      button.disabled = false;
    }
  });
}
function row(parent, text) {
  const line = document.createElement("div");
  line.className = "row";
  const span = document.createElement("span");
  span.textContent = text;
  line.append(span);
  parent.append(line);
  return (label, fn) => {
    const b = document.createElement("button");
    b.textContent = label;
    action(b, fn);
    line.append(b);
  };
}
function clearInvite() {
  invitationMode = "";
  $("secret").value = "";
  $("secret").type = "password";
  $("reveal").textContent = "顯示";
  $("invite").hidden = true;
}
async function copy(text) {
  await navigator.clipboard.writeText(text);
  $("notice").textContent = "已複製";
}
function render(state) {
  $("pending").hidden = !state.restorePending;
  $("shares").replaceChildren();
  $("connections").replaceChildren();
  if (!state.connections.length) $("connections").textContent = "尚無連線";
  for (const { mode, state: phase, error, privateUrl } of state.shares) {
    const button = row(
      $("shares"),
      `${mode} · ${labels[phase]} ${error ? error.code + "：" + error.message : ""}`,
    );
    if (phase === "ready") {
      if (privateUrl) button("複製私人網址", () => copy(privateUrl));
      else
        button("建立邀請", async () => {
          const invite = await api("invitations", { mode });
          clearInvite();
          invitationMode = mode;
          expires = Date.parse(invite.expiresAt);
          $("expiry").textContent =
            mode + " · 有效至 " + new Date(expires).toLocaleTimeString();
          $("secret").value = invite.invitation;
          $("invite").hidden = false;
        });
    }
    if (phase !== "off")
      button("關閉入口", () => api("shares/" + mode, undefined, "DELETE"));
  }
  for (const c of state.connections) {
    const extra = c.expiresAt
      ? " · 期限 " + new Date(c.expiresAt).toLocaleTimeString()
      : "";
    const button = row(
      $("connections"),
      [
        c.mode,
        labels[c.state],
        c.peer,
        labels[c.route],
        c.error?.code,
        c.error?.message,
      ]
        .filter(Boolean)
        .join(" · ") + extra,
    );
    if (c.state === "pending") {
      for (const [text, decision] of [
        ["允許一次", "approve"],
        ["拒絕", "reject"],
      ]) {
        button(text, () => api(`requests/${c.id}/decision`, { decision }));
      }
      continue;
    }
    if (c.desktopUrl)
      button("開啟桌面", async () => {
        const grant = await api(`sessions/${c.id}/open`, {});
        const form = document.createElement("form");
        form.method = "post";
        form.action = grant.url;
        form.target = "_blank";
        form.rel = "noopener";
        const input = document.createElement("input");
        input.type = "hidden";
        input.name = "code";
        input.value = grant.code;
        form.append(input);
        document.body.append(form);
        form.submit();
        form.remove();
      });
    button(c.state === "failed" ? "清除" : "中斷", () =>
      api("sessions/" + c.id, undefined, "DELETE"),
    );
  }
}
async function refresh() {
  if (refreshing || !token) return;
  refreshing = true;
  try {
    const state = await api("status");
    if (
      invitationMode &&
      (Date.now() >= expires ||
        !state.shares.some(
          (s) => s.mode === invitationMode && s.state === "ready",
        ) ||
        state.connections.some(
          (c) => c.mode === invitationMode && c.state === "pending",
        ))
    )
      clearInvite();
    const key = JSON.stringify(state);
    if (key !== previous) {
      render(state);
      previous = key;
    }
    const url = state.shares.some((s) => s.state === "starting")
      ? (await api("authorization")).url
      : "";
    $("authorize").hidden = !url;
    $("authorize").href = url;
  } catch (error) {
    $("notice").textContent = "管理服務無法連線：" + error.message;
  } finally {
    refreshing = false;
  }
}
action($("login"), async () => {
  const code = new FormData($("login")).get("code").trim().toUpperCase();
  $("login").reset();
  token = (await api("login", { code })).token;
  $("login").hidden = true;
  $("panel").hidden = false;
});
action($("share"), async () => {
  const data = new FormData($("share"));
  const modes = data.getAll("modes");
  if (!modes.length) throw new Error("請選擇連線方式。");
  if (!confirm("允許在需要時開啟 TailRemote Direct Network？")) return;
  if (
    modes.includes("funnel") &&
    !confirm("確定要向網際網路公開 Funnel 配對頁？")
  )
    return;
  await api("shares", { modes, source: data.get("source") });
});
action($("stop"), () => api("shares/all", undefined, "DELETE"));
action($("connect"), async () => {
  const invitation = new FormData($("connect")).get("invitation");
  $("connect").reset();
  await api("connections", { invitation });
});
action($("copy"), () => copy($("secret").value));
action($("reveal"), () => {
  const show = $("secret").type === "password";
  $("secret").type = show ? "text" : "password";
  $("reveal").textContent = show ? "隱藏" : "顯示";
});
setInterval(refresh, 1500);
