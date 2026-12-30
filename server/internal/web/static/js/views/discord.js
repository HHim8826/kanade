import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get, post } from '../api.js';
import { LOCALES, lang, tr, words } from '../i18n.js';
import { errorSaid } from '../reasons.js';
import { device, deviceName } from '../presence.js';
import { keepInAddress, parseHash } from '../router.js';
import { siteName } from '../site.js';
import { ErrorBox, Icon, Labeled, Spinner, Tip, copyText, html, toast } from '../ui.js';
import { confirmDialog } from './organize.js';

// Discord's status (review #135): the server shows what this account plays as its owner's Discord
// status, like Spotify's: the owner links their Discord account once (Discord's OAuth, with the
// presence permission of the Social SDK), and nothing runs on their computer or phone. What is
// shown is the owner's choice; audio addresses and logins never leave Kanade, covers only as chosen.

const results = words({
  linked: ['已連結 Discord。開始播放後，你的 Discord 狀態會顯示正在聽的歌。', 'info'],
  denied: ['你在 Discord 取消了授權，沒有連結。', 'error'],
  expired: ['這次連結已過期，請再按一次「連結 Discord 帳號」。', 'error'],
  scope: ['Discord 沒有給「更新狀態」的權限：請確認應用程式已開啟 Social SDK，再連結一次。', 'error'],
  refused: ['Discord 拒絕了這次連結：請確認 Client ID、Client Secret 與 OAuth2 Redirects 的網址都正確。', 'error'],
  failed: ['連結失敗：Discord 沒有回應，請稍後再試。', 'error'],
});

const statuses = words([['idle', '閒置##discord'], ['online', '線上'], ['dnd', '請勿打擾']]);

// DiscordSettings is the settings page's; first is the page's read of it, shown until this one's.
export function DiscordSettings({ first }) {
  const [info, setInfo] = useState(first || null);
  const [error, setError] = useState(null);
  // Changes are counted: a read begun before the latest change shows nothing of it (review #178).
  const changes = useRef(0);
  const load = () => {
    const my = changes.current;
    return get('/discord', { timeout: 10000 }).then((r) => {
      if (my !== changes.current) return;
      setInfo(r);
      setError(null);
    }, (e) => my === changes.current && setError(e));
  };
  useEffect(() => {
    load();
    // Back from Discord: say how it went, once.
    const r = parseHash().query.get('discord');
    if (r && results[r]) {
      toast(...results[r]);
      keepInAddress('settings?s=linked');
    }
  }, []);
  // Linked: how it is doing, now and then.
  useEffect(() => {
    if (!info || !info.link) return;
    const t = setInterval(load, 15000);
    return () => clearInterval(t);
  }, [info && !!info.link]);
  const link = async () => {
    try {
      location.href = (await post('/discord/link')).url;
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  // change shows what was chosen at once and saves only that, one save after another: two choices
  // made quickly both hold (review #178).
  const saves = useRef(Promise.resolve());
  const change = (patch) => {
    const my = ++changes.current;
    setInfo((i) => (i && i.link ? { ...i, link: { ...i.link, ...patch, show: { ...i.link.show, ...patch.show } } } : i));
    saves.current = saves.current.then(() => api('PATCH', '/discord/link', patch)).then(() => {}, (e) => toast(e.message, 'error'))
      .then(() => my === changes.current && load());
  };
  const unlink = () => confirmDialog(() => ({
    title: tr('解除 Discord 連結'), action: tr('解除連結'), danger: true,
    children: html`<p>${tr('{siteName} 會停止更新你的 Discord 狀態，並向 Discord 撤銷這次授權。之後要再顯示，需要重新連結。', { siteName: siteName() })}</p>`,
    onConfirm: () => api('DELETE', '/discord/link').then(load),
  }));
  const l = info && info.link;
  const st = info && info.state;
  const ready = info && info.client_id && info.has_secret;
  // Browsers to follow: this one, any, the one followed now and those playing now.
  const browsers = new Map([[device, tr('這個瀏覽器（{name}）', { name: deviceName() })]]);
  for (const p of info ? info.players : []) if (!browsers.has(p.device)) browsers.set(p.device, p.device_name || tr('另一個瀏覽器'));
  return html`<${Tip} as="h2" className="section-title" tip=${tr('在你的 Discord 個人狀態顯示正在播放的歌（「正在聽 {siteName}」）。由伺服器回報，不必安裝程式，只在播放時連上 Discord。會送出歌名和下面選的歌手、專輯、進度、封面網址，不送音檔網址或登入資訊。', { siteName: siteName() })}>${tr('Discord 狀態')}<//>
    <div class="card pad discord-settings">
      <${ErrorBox} error=${error} onRetry=${load} />
      ${!info && !error && html`<${Spinner} />`}
      ${info && html`<${AppForm} info=${info} onSaved=${load} />`}
      ${info && !l && html`<div class="actions">
        <button class="btn filled" disabled=${!ready} onClick=${link}><${Icon} name="link" />${tr('連結 Discord 帳號')}</button>
        ${!ready && html`<span class="sub">${tr('先填好上面的 Client ID 與 Client Secret。')}</span>`}
      </div>`}
      ${l && html`<div class="discord-link">
        <div class="toggle-row">
          <span class="grow"><span class="title">${tr('已連結 {name}', { name: l.name })}</span>
            <span class=${'sub' + (l.error ? ' state-failed' : st.connected ? ' state-completed' : '')}>${l.error ? errorSaid(l)
              : st.connected ? tr('已連上 Discord{showing}', { showing: st.showing ? tr('，顯示「{showing}」', { showing: st.showing }) : '' }) : st.error ? tr('連線失敗，稍後重試：{error}', { error: errorSaid(st) }) : tr('沒有在播放時不連線')}</span></span>
          ${l.error ? html`<button class="btn tonal" disabled=${!ready} onClick=${link}>${tr('重新連結')}</button>` : ''}
          <button class="btn text" onClick=${unlink}>${tr('解除連結')}</button>
        </div>
        <${Labeled} label=${tr('顯示哪個瀏覽器播放的歌')}>
          <select value=${l.follow} onChange=${(e) => change({ follow: e.target.value, follow_name: browsers.get(e.target.value) || '' })}>
            <option value="">${tr('任何裝置（最近開始播放的）')}</option>
            ${[...browsers].map(([d, name]) => html`<option key=${d} value=${d}>${name}</option>`)}
            ${l.follow && !browsers.has(l.follow) && html`<option value=${l.follow}>${l.follow_name || tr('另一個瀏覽器')}</option>`}
          </select><//>
        <div class="chips" role="group" aria-label=${tr('顯示的內容')}>
          <span class="chip-check on">${tr('歌名')}</span>
          ${[['artist', tr('歌手')], ['album', tr('專輯##one')], ['time', tr('播放進度')]].map(([k, label]) => html`<label key=${k} class="chip-check">
            <input type="checkbox" checked=${l.show[k]} onChange=${(e) => change({ show: { [k]: e.target.checked } })} />${label}</label>`)}
          <label class="chip-check"><input type="checkbox" checked=${l.show.paused === 'show'}
            onChange=${(e) => change({ show: e.target.checked ? { paused: 'show', locale: lang.get().code } : { paused: 'clear' } })} />${tr('暫停時顯示「已暫停」（最多 10 分鐘）')}</label>
        </div>
        ${l.show.paused === 'show' && html`<label class="field">${tr('「已暫停」的語言')}
          <select value=${l.show.locale || LOCALES[0].code} onChange=${(e) => change({ show: { locale: e.target.value } })}>
            ${LOCALES.map((x) => html`<option key=${x.code} value=${x.code} lang=${x.code}>${x.name}</option>`)}
          </select></label>`}
        <label class="field">${tr('專輯封面')}
          <select value=${l.show.cover || 'bangumi'} onChange=${(e) => change({ show: { cover: e.target.value } })}>
            <option value="bangumi">${tr('只用專輯綁定的 Bangumi 條目封面（公開圖片）')}</option>
            <option value="all">${tr('也用 {siteName} 的封面（會產生公開的封面網址）', { siteName: siteName() })}</option>
            <option value="none">${tr('不顯示封面')}</option>
          </select></label>
        ${l.show.cover === 'all' && html`<p class="hint tight">${tr('沒有 Bangumi 條目的專輯會用一個猜不到的公開網址提供封面，Discord 的狀態資料看得到你的網域；改回其他選項後網址失效。')}</p>`}
        <${Labeled} label=${tr('播放時你在 Discord 的線上狀態')} tip=${tr('播放時以這個狀態連上 Discord；你在其他裝置上線時，Discord 會合併顯示。設成隱身時，播放中好友仍可能看到你。')}>
          <select value=${l.status} onChange=${(e) => change({ status: e.target.value })}>
            ${statuses.map(([k, label]) => html`<option key=${k} value=${k}>${label}</option>`)}
          </select><//>
      </div>`}
    </div>`;
}

// AppForm sets the Discord application the link is made with ("正在聽 <its name>").
function AppForm({ info, onSaved }) {
  const [id, setId] = useState(info.client_id || '');
  const [secret, setSecret] = useState('');
  const [image, setImage] = useState(info.image || '');
  const [busy, setBusy] = useState(false);
  const dirty = id !== (info.client_id || '') || secret !== '' || image !== (info.image || '');
  const save = async () => {
    setBusy(true);
    try {
      await api('PUT', '/discord/app', { client_id: id.trim(), client_secret: secret.trim(), image: image.trim() });
      setSecret('');
      toast(tr('已儲存'));
      onSaved();
    } catch (e) {
      toast(e.message, 'error');
    }
    setBusy(false);
  };
  const copy = () => copyText(info.redirect_uri).then(() => toast(tr('已複製')), () => toast(tr('無法複製，請手動選取'), 'error'));
  return html`<details class="app-setup" open=${!(info.client_id && info.has_secret)}>
    <summary>${tr('Discord 應用程式{client_id}', { client_id: info.client_id ? tr('：{client_id}', { client_id: info.client_id }) : tr('（還沒設定）') })}</summary>
    <ol class="steps">
      <li>${tr('到 {link} 建立應用程式，名稱填「{siteName}」（狀態會顯示「正在聽」加上應用程式的名稱，之後改了站名，這裡也要一起改）；可以在 App Icon 上傳圖示。',
        { link: html`<a class="link" href="https://discord.com/developers/applications" target="_blank" rel="noopener noreferrer">Discord Developer Portal</a>`, siteName: siteName() })}</li>
      <li>${tr('左側「Discord Social SDK」→「Getting Started」填表送出，開啟 Social SDK（這樣 Discord 才會給「更新狀態」的權限；不需要下載 SDK）。')}</li>
      <li>${tr('「OAuth2」→「Redirects」加入下面這個網址並儲存：')}
        <div class="command"><code>${info.redirect_uri}</code><button class="btn text" onClick=${copy}><${Icon} name="copy" />${tr('複製')}</button></div></li>
      <li>${tr('把同一頁的 Client ID 與 Client Secret 填在下面。Secret 只存在伺服器上，不會再顯示。')}</li>
    </ol>
    <div class="form-grid">
      <label class="field">Client ID<input value=${id} inputmode="numeric" placeholder=${tr('例如 1234567890123456789')} onInput=${(e) => setId(e.target.value)} /></label>
      <label class="field">Client Secret<input type="password" value=${secret} autocomplete="off"
        placeholder=${info.has_secret ? tr('已設定（要更換才填）') : tr('從 OAuth2 頁複製')} onInput=${(e) => setSecret(e.target.value)} /></label>
      <label class="field span">${tr('圖示（選填）')}<input value=${image} placeholder=${tr('Rich Presence → Art Assets 上傳的圖片名稱，或 https 圖片網址')}
        onInput=${(e) => setImage(e.target.value)} /></label>
    </div>
    <div class="actions"><button class="btn filled" disabled=${busy || !dirty} onClick=${save}>${tr('儲存')}</button></div>
  </details>`;
}
