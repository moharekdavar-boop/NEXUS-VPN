import React, { useEffect, useState } from "react";

type Lang = "fa" | "en";

interface NodeItem {
  id: string;
  name: string;
  host: string;
  region: string;
  status: string;
  config_revision: number;
}

const copy = {
  fa: {
    title: "NEXUS VPN — پنل مدیریت مرکزی",
    subtitle: "مدیریت کاربران، نودها، پلن‌ها و اشتراک‌ها",
    health: "وضعیت هسته",
    loginTitle: "ورود مدیر / نماینده",
    username: "نام کاربری",
    password: "رمز عبور",
    totp: "کد دو مرحله‌ای (اختیاری)",
    loginBtn: "ورود به پنل",
    logoutBtn: "خروج",
    createUserTitle: "ساخت سریع کاربر و اشتراک",
    trafficGB: "حجم (گیگابایت؛ ۰ = نامحدود)",
    durationDays: "مدت (روز)",
    createBtn: "ایجاد کاربر",
    nodesTitle: "سرورها و نودهای متصل",
    refreshNodes: "بروزرسانی نودها",
    noNodes: "هنوز نودی ثبت نشده است.",
  },
  en: {
    title: "NEXUS VPN — Central Control",
    subtitle: "Users, Nodes, Plans & Subscriptions",
    health: "Core Health",
    loginTitle: "Admin / Reseller Sign In",
    username: "Username",
    password: "Password",
    totp: "2FA / TOTP Code (optional)",
    loginBtn: "Sign In",
    logoutBtn: "Sign Out",
    createUserTitle: "Quick Create User & Subscription",
    trafficGB: "Traffic GB (0 = unlimited)",
    durationDays: "Duration (Days)",
    createBtn: "Create User",
    nodesTitle: "Connected Nodes",
    refreshNodes: "Refresh Nodes",
    noNodes: "No nodes registered yet.",
  },
};

export default function App() {
  const [lang, setLang] = useState<Lang>("fa");
  const [dark, setDark] = useState<boolean>(true);
  const [health, setHealth] = useState<string>("checking...");
  const [token, setToken] = useState<string>(() => localStorage.getItem("nexus_token") || "");

  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [totpCode, setTotpCode] = useState("");
  const [message, setMessage] = useState<string>("");

  const [newUser, setNewUser] = useState("");
  const [newPass, setNewPass] = useState("");
  const [trafficGB, setTrafficGB] = useState<number>(100);
  const [durationDays, setDurationDays] = useState<number>(30);

  const [nodes, setNodes] = useState<NodeItem[]>([]);

  const t = copy[lang];

  useEffect(() => {
    document.documentElement.lang = lang;
    document.documentElement.dir = lang === "fa" ? "rtl" : "ltr";
  }, [lang]);

  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
  }, [dark]);

  useEffect(() => {
    fetch("/healthz")
      .then((r) => (r.ok ? r.json() : Promise.reject()))
      .then((d) => setHealth(d.status || "ok"))
      .catch(() => setHealth("offline"));
  }, []);

  const loadNodes = async (jwt: string) => {
    try {
      const res = await fetch("/api/v1/nodes", {
        headers: { Authorization: `Bearer ${jwt}` },
      });
      if (!res.ok) return;
      const data = await res.json();
      setNodes(Array.isArray(data.nodes) ? data.nodes : []);
    } catch {
      // خطای شبکه نادیده گرفته می‌شود
    }
  };

  useEffect(() => {
    if (token) {
      loadNodes(token);
    }
  }, [token]);

  const handleLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    setMessage("");
    try {
      const res = await fetch("/api/v1/auth/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username, password, totp_code: totpCode }),
      });
      const data = await res.json();
      if (!res.ok || !data.token) {
        setMessage(data.error || "Login failed");
        return;
      }
      localStorage.setItem("nexus_token", data.token);
      setToken(data.token);
      setPassword("");
      setTotpCode("");
    } catch {
      setMessage("Network error");
    }
  };

  const handleLogout = () => {
    localStorage.removeItem("nexus_token");
    setToken("");
    setNodes([]);
  };

  const handleCreateUser = async (e: React.FormEvent) => {
    e.preventDefault();
    setMessage("");
    try {
      const res = await fetch("/api/v1/users", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify({
          username: newUser,
          password: newPass,
          traffic_gb: Number(trafficGB),
          duration_days: Number(durationDays),
          max_devices: 2,
        }),
      });
      const data = await res.json();
      if (!res.ok) {
        setMessage(data.error || "Create failed");
        return;
      }
      setMessage(`Created: ${newUser} | sub_token: ${data.sub_token}`);
      setNewUser("");
      setNewPass("");
    } catch {
      setMessage("Network error");
    }
  };

  return (
    <div className="min-h-screen bg-slate-100 text-slate-900 dark:bg-slate-950 dark:text-slate-100 transition-colors">
      <header className="border-b border-slate-200 dark:border-slate-800 bg-white/80 dark:bg-slate-900/80 backdrop-blur px-6 py-4 flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-lg font-bold">{t.title}</h1>
          <p className="text-xs text-slate-500 dark:text-slate-400">{t.subtitle}</p>
        </div>
        <div className="flex items-center gap-2 text-xs">
          <span className="px-2.5 py-1 rounded-full bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 font-medium">
            {t.health}: {health}
          </span>
          <button
            type="button"
            onClick={() => setLang(lang === "fa" ? "en" : "fa")}
            className="px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800"
          >
            {lang === "fa" ? "English" : "فارسی"}
          </button>
          <button
            type="button"
            onClick={() => setDark(!dark)}
            className="px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800"
          >
            {dark ? "Light" : "Dark"}
          </button>
          {token && (
            <button
              type="button"
              onClick={handleLogout}
              className="px-3 py-1.5 rounded-lg bg-rose-600 text-white hover:bg-rose-700"
            >
              {t.logoutBtn}
            </button>
          )}
        </div>
      </header>

      <main className="max-w-5xl mx-auto p-6 space-y-6">
        {message && (
          <div className="p-3 rounded-xl bg-indigo-500/15 border border-indigo-500/30 text-sm break-all">
            {message}
          </div>
        )}

        {!token ? (
          <form
            onSubmit={handleLogin}
            className="max-w-md mx-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-2xl p-6 space-y-4 shadow-sm"
          >
            <h2 className="text-base font-semibold">{t.loginTitle}</h2>
            <input
              type="text"
              placeholder={t.username}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              className="w-full px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-transparent"
              required
            />
            <input
              type="password"
              placeholder={t.password}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              className="w-full px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-transparent"
              required
            />
            <input
              type="text"
              placeholder={t.totp}
              value={totpCode}
              onChange={(e) => setTotpCode(e.target.value)}
              className="w-full px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-transparent"
            />
            <button
              type="submit"
              className="w-full py-2.5 rounded-xl bg-indigo-600 hover:bg-indigo-700 text-white font-medium"
            >
              {t.loginBtn}
            </button>
          </form>
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 gap-6">
            <form
              onSubmit={handleCreateUser}
              className="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-2xl p-6 space-y-4"
            >
              <h2 className="text-base font-semibold">{t.createUserTitle}</h2>
              <input
                type="text"
                placeholder={t.username}
                value={newUser}
                onChange={(e) => setNewUser(e.target.value)}
                className="w-full px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-transparent"
                required
              />
              <input
                type="password"
                placeholder={t.password}
                value={newPass}
                onChange={(e) => setNewPass(e.target.value)}
                className="w-full px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-transparent"
                required
              />
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="block text-xs mb-1 text-slate-500">{t.trafficGB}</label>
                  <input
                    type="number"
                    min={0}
                    value={trafficGB}
                    onChange={(e) => setTrafficGB(Number(e.target.value))}
                    className="w-full px-3 py-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-transparent"
                  />
                </div>
                <div>
                  <label className="block text-xs mb-1 text-slate-500">{t.durationDays}</label>
                  <input
                    type="number"
                    min={1}
                    value={durationDays}
                    onChange={(e) => setDurationDays(Number(e.target.value))}
                    className="w-full px-3 py-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-transparent"
                  />
                </div>
              </div>
              <button
                type="submit"
                className="w-full py-2.5 rounded-xl bg-emerald-600 hover:bg-emerald-700 text-white font-medium"
              >
                {t.createBtn}
              </button>
            </form>

            <div className="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-2xl p-6 space-y-4">
              <div className="flex items-center justify-between">
                <h2 className="text-base font-semibold">{t.nodesTitle}</h2>
                <button
                  type="button"
                  onClick={() => loadNodes(token)}
                  className="px-3 py-1.5 text-xs rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800"
                >
                  {t.refreshNodes}
                </button>
              </div>
              {nodes.length === 0 ? (
                <p className="text-sm text-slate-500">{t.noNodes}</p>
              ) : (
                <ul className="space-y-2 text-sm">
                  {nodes.map((n) => (
                    <li
                      key={n.id}
                      className="p-3 rounded-xl border border-slate-200 dark:border-slate-800 flex items-center justify-between"
                    >
                      <div>
                        <div className="font-medium">{n.name}</div>
                        <div className="text-xs text-slate-500">
                          {n.host} • {n.region || "global"}
                        </div>
                      </div>
                      <span className="text-xs px-2.5 py-1 rounded-full bg-slate-200 dark:bg-slate-800">
                        {n.status} (rev {n.config_revision})
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </div>
        )}
      </main>
    </div>
  );
}