import { useEffect, useState } from '../../vendor/hooks.module.js';
import { get, post } from '../api.js';
import { Said, tr } from '../i18n.js';
import { loginWithPasskey, passkeyMessage, passkeysSupported } from '../passkey.js';
import { iconURL, site } from '../site.js';
import { useStore } from '../store.js';
import { ErrorBox, Icon, html } from '../ui.js';
import { LanguagePicker } from './language.js';

export function Login({ onLogin }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const s = useStore(site);
  // The passkey button shows only once a passkey was added (in the settings) and the browser can use
  // it. The form shows once that is known, whole, so nothing moves under the user's hands: null is
  // still asking, for at most three seconds; a failure or no answer shows the password alone.
  const [passkeys, setPasskeys] = useState(() => (passkeysSupported() ? null : false));
  useEffect(() => {
    if (passkeys !== null) return;
    get('/passkeys/available', { allow401: true, timeout: 3000 }).then((r) => setPasskeys(!!r.available), () => setPasskeys(false));
  }, []);
  const withPasskey = async () => {
    setBusy(true);
    setError(null);
    try {
      await loginWithPasskey();
      onLogin();
    } catch (err) {
      if (passkeyMessage(err)) setError(new Said(() => passkeyMessage(err)));
      setBusy(false);
    }
  };
  const submit = async (e) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await post('/login', { username, password, device: 'web: ' + navigator.userAgent.slice(0, 240), cookie: true }, { allow401: true });
      onLogin();
    } catch (err) {
      // Refused for guesses from elsewhere: not this person's mistake, and not over in 15 minutes
      // while it goes on (review #182).
      const everyone = err.body && err.body.reason === 'throttled_all';
      setError(err.status === 401 ? new Said(() => tr('帳號或密碼錯誤'))
        : everyone ? new Said(() => tr('最近有許多來自其他地方的錯誤密碼，暫時不接受新裝置用密碼登入。請改用 passkey，或用曾經登入過的瀏覽器登入。'))
          : err.status === 429 ? new Said(() => tr('嘗試次數過多，請 15 分鐘後再試')) : err);
      setBusy(false);
    }
  };
  if (passkeys === null) return html`<main class="login" aria-busy="true"><div class="spinner"></div></main>`;
  return html`<main class="login">
    <form class="card pad login-card" onSubmit=${submit}>
      <div class="brand">${s.icon ? html`<img class="brand-icon" src=${iconURL(s.icon, 192)} alt="" />` : html`<${Icon} name="library" size=${40} />`}<h1>${s.name}</h1></div>
      <label class="field"><span>${tr('帳號##login')}</span><input autocomplete="username" value=${username} onInput=${(e) => setUsername(e.target.value)} required /></label>
      <label class="field"><span>${tr('密碼')}</span><input type="password" autocomplete="current-password" value=${password} onInput=${(e) => setPassword(e.target.value)} required /></label>
      <${ErrorBox} error=${error} />
      <button class="btn filled wide" disabled=${busy}>${busy ? tr('登入中…') : tr('登入')}</button>
      ${passkeys && html`<div class="or"><span>${tr('或')}</span></div>
        <button type="button" class="btn outlined wide" disabled=${busy} onClick=${withPasskey}><${Icon} name="passkey" />${tr('使用 passkey 登入')}</button>`}
    </form>
    <${LanguagePicker} />
  </main>`;
}
