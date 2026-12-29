import { tr } from './i18n.js';
import { useNames } from './views/works.js';

// What the edit log says (D17): the server keeps an edit as a code and its parameters, said here in
// the language shown. The texts are those of internal/library/said.go (scripts/check-web.mjs
// compares them).
const summaries = {
  'track.edit': (p) => tr('編輯歌曲「{title}」', p),
  'track.restore': (p) => tr('恢復歌曲「{title}」的原標籤', p),
  'track.delete': (p) => tr('永久刪除歌曲「{title}」', p),
  'track.uses': (p) => tr('修改「{title}」的作品用途', p),
  'tracks.edit': (p) => tr('修改 {n} 首歌的資訊##log', p),
  'tracks.place': (p) => tr('將 {n} 首歌放進「{title}」', p),
  'album.edit': (p) => tr('編輯專輯「{title}」', p),
  'album.cover': (p) => tr('更換「{title}」的封面', p),
  'album.sections': (p) => tr('編輯「{title}」的區段名稱', p),
  'album.restore': (p) => tr('恢復「{title}」的原標籤', p),
  'album.merge': (p) => tr('將「{from}」合併到「{into}」', p),
  'album.split': (p) => tr('從「{from}」拆分出「{title}」（{n} 首）', p),
  'album.take': (p) => tr('從「{title}」移除 {n} 首', p),
  'album.remove': (p) => tr('移除專輯「{title}」', p),
  'album.identify': (p) => tr('套用 MusicBrainz 資料到「{title}」', p),
  'album.vgmdb': (p) => tr('套用 VGMdb 資料到「{title}」', p),
  'album.work': (p) => tr('將「{title}」關聯到作品「{work}」', p),
  'album.work_to': (p) => tr('「{title}」的作品從「{old}」改為「{work}」', p),
  'album.work_off': (p) => tr('解除「{title}」與作品「{work}」的關聯', p),
  'album.entry': (p) => tr('將「{title}」綁定 Bangumi 條目「{work}」', p),
  'album.entry_off': (p) => tr('解除「{title}」的 Bangumi 條目', p),
  'albums.edit': (p) => tr('修改 {n} 張專輯的資訊##log', p),
  'albums.remove': (p) => tr('移除 {n} 張專輯##log', p),
  'albums.merge': (p) => tr('將 {n} 張專輯合併到「{title}」（{songs} 首）', p),
  'albums.work': (p) => tr('將 {n} 張專輯關聯到作品「{work}」', p),
  'albums.folder': (p) => tr('依資料夾整理專輯「{title}」（{songs} 首）', p),
  'albums.folders': (p) => tr('依資料夾整理 {n} 張專輯（{songs} 首）', p),
  'albums.collect': (p) => tr('將下載整理成合集「{title}」（{songs} 首）', p),
  'albums.new_class': (p) => tr('將 {n} 張專輯加入新分類「{name}」', p),
  'albums.class': (p) => tr('將 {n} 張專輯加入「{name}」', p),
  'albums.unclass': (p) => tr('將 {n} 張專輯移出「{name}」', p),
  'albums.classes': (p) => tr('調整 {n} 張專輯的分類', p),
  'class.delete': (p) => tr('刪除分類「{name}」', p),
  'artist.rename': (p) => tr('歌手改名：{old} → {name}', p),
  'artist.merge': (p) => tr('合併歌手：{old} → {name}', p),
  'artist.split': (p) => tr('拆分「{name}」', p),
  'artists.split': () => tr('拆分歌手名稱'),
  'aliases.edit': (p) => tr('編輯「{name}」的別名', p),
  'store.remove': (p) => tr('移除儲存位置「{name}」（{songs} 首）', p),
  'undo': ({ what }) => tr('撤回：{what}', { what: typeof what === 'object' ? said(what) : what }),
};

const said = (g) => (summaries[g.code] ? summaries[g.code](g.params || {}) : g.summary || g.code);

// editSummary says what an edit was; one from before the codes, or of a newer server, as the server
// wrote it.
export const editSummary = said;

// What the values of an edit stand for (old_is, new_is).
const values = {
  none: () => tr('（無）'),
  name: ({ name }) => name,
  work: ({ id }) => tr('（作品 {id}）', { id }),
  used: ({ in: work, use, note }) => {
    const name = useNames[use] ? tr('{name}（{use}）', { name: valueSaid([work]), use: useNames[use] }) : valueSaid([work]);
    return note ? `${name} ${note}` : name;
  },
  category_gone: () => tr('（已刪除的分類）'),
  favorite: () => tr('已收藏'),
  no_favorite: () => tr('未收藏'),
  by_tags: () => tr('依標籤'),
  by_folder: () => tr('依資料夾'),
  collection: ({ title }) => tr('合集「{title}」', { title }),
};

export const valueSaid = (list) => list.map((v) => (values[v.code] ? values[v.code](v.params || {}) : '')).join(tr('、'));
