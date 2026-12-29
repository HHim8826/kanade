import { LOCALES, browserLocale, chooseLang, lang, tr } from '../i18n.js';
import { useStore } from '../store.js';
import { Icon, html, toast } from '../ui.js';

// choose shows the language, or says it could not be loaded and offers to try again.
const choose = (choice) => chooseLang(choice).catch(() => {
  if (lang.get().choice !== choice) toast(tr('沒能載入這個語言'), 'error', { label: tr('重試'), onClick: () => choose(choice) });
});

// LanguagePicker chooses the interface's language: each under its own name, or as the browser asks.
// Never chosen, it is the first.
export function LanguagePicker({ id }) {
  const { choice, code } = useStore(lang);
  const pick = (e) => {
    const to = e.target.value;
    choose(to).then(() => { e.target.value = lang.get().choice || LOCALES[0].code; }); // not loaded: as it is
  };
  return html`<span class="language"><${Icon} name="language" size=${20} /><select id=${id} aria-label=${code === 'en' ? 'Language' : tr('語言') + ' (Language)'} value=${choice || LOCALES[0].code} onChange=${pick}>
    ${LOCALES.map((l) => html`<option key=${l.code} value=${l.code} lang=${l.code}>${l.name}</option>`)}
    <option value="auto">${tr('跟隨瀏覽器（{name}）', { name: browserLocale().name })}</option>
  </select></span>`;
}
