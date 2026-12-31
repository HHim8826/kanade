package reason

// reasons are the errors a client can say, by code: the texts the server writes them with, their
// parameters in braces. A code and its parameters stay as they are for good; a text that changes
// keeps its old wording beside the new one, for what is stored. The client has the same codes
// (js/reasons.js; scripts/check-web.mjs compares them).
var reasons = []struct {
	code  string
	texts []string
}{
	// anything
	{"not_found", []string{"not found"}},
	{"no_album", []string{
		"no such album",
		"not found: album {id}",
		"no such album: {id}",
	}},
	{"no_song", []string{
		"no such track",
		"not found: song {id}",
		"not found: track {id}",
	}},
	{"no_category", []string{
		"not found: category {id}",
		"there is no category {id}",
	}},
	{"no_work", []string{
		"no such work",
		"not found: work {id}",
	}},
	{"changed_since", []string{"changed since it was shown"}},
	{"already_undone", []string{"this change was already undone"}},
	{"nothing_to_undo", []string{"nothing in this change can be undone"}},
	{"nothing_to_change", []string{"nothing to change"}},
	{"internal", []string{"internal error"}},
	{"too_long", []string{"{field} is too long"}},
	{"search_long", []string{"search too long"}},
	{"no_ffmpeg", []string{
		"converting this format needs FFmpeg, which the server does not have",
		"splitting by the CUE sheet needs FFmpeg, which the server does not have",
		"FFmpeg is not installed, so loudness cannot be measured",
		"FFmpeg is not installed, so songs cannot be analyzed",
	}},

	// signing in
	{"wrong_password", []string{"wrong password"}},
	{"wrong_login", []string{"wrong username or password"}},
	{"throttled", []string{"too many failed logins; try again later"}},
	{"not_signed_in", []string{"not logged in"}},
	{"password_short", []string{"password must be at least 10 characters"}},
	{"password_same", []string{"the new password is the current one"}},
	{"no_username", []string{"username is empty"}},
	{"setup_code", []string{"wrong setup code"}},
	{"setup_closed", []string{
		"setup is not open",
		"an account already exists",
	}},
	{"no_login", []string{"no such login"}},
	{"current_login", []string{"this is the login in use: log out instead"}},
	{"passkey_unknown", []string{"this passkey is not registered here"}},
	{"passkey_expired", []string{"the passkey request expired or was already used; try again"}},
	{"passkey_exists", []string{"this passkey is already added"}},
	{"passkey_many", []string{"an account can have at most 20 passkeys"}},
	{"passkey_throttled", []string{"too many passkey requests; try again later"}},
	{"passkey_https", []string{"passkeys need the site's https address"}},
	{"passkey_verify", []string{"the passkey response is not valid: the user was not verified on the device (fingerprint, face or PIN)"}},
	{"passkey_bad", []string{"the passkey response is not valid"}},
	{"name_empty", []string{
		"the name is empty",
		"name cannot be empty",
		"give a name",
	}},

	// the library
	{"title_empty", []string{
		"title cannot be empty",
		"a new album needs a title",
		"an album needs a title and songs",
	}},
	{"date_form", []string{"date is YYYY-MM-DD"}},
	{"number_range", []string{"{field} must be a number from {from} to {to}"}},
	{"category_exists", []string{"a category of that name exists"}},
	{"category_long", []string{"a category name is at most 100 characters"}},
	{"category_name", []string{"a category needs a name"}},
	{"works_many", []string{
		"an album is linked to at most {n} works",
		"album {id} is linked to {n} works already, the most there can be",
	}},
	{"work_unlinked", []string{"the album is not linked to work {id}"}},
	{"artist_same", []string{
		"“{keep}” already counts as “{name}”",
		"「{keep}」已經記為「{name}」",
	}},
	{"artist_two", []string{
		"two different artists",
		"two different names",
	}},
	{"place_taken", []string{"the album already has this file at that disc and track number"}},
	{"album_merged", []string{
		"album {id} was merged into another one",
		"the target album was itself merged into another one",
	}},
	{"album_itself", []string{"cannot merge an album into itself"}},
	{"entries_other", []string{
		"some entries are not on this album",
		"entry {id} is not on this album",
	}},
	{"smart_many", []string{"at most 20 conditions"}},
	{"smart_fixed", []string{"a smart playlist picks its songs itself"}},
	{"bookmark_name", []string{
		"a bookmark needs a name",
		"a bookmark's name is at most 100 characters, its note 500",
	}},
	{"bookmark_place", []string{"the place is outside the song"}},
	{"gallery_changed", []string{"the gallery changed meanwhile: load it again"}},
	{"no_picture", []string{
		"no picture",
		"no such picture",
		"no such cover",
	}},
	{"cover_bad", []string{"the cover must be a JPEG or PNG image of at most 16 MB"}},
	{"no_lyrics", []string{"no lyrics"}},
	{"playlist_picks", []string{"choose songs"}},
	{"albums_picks", []string{
		"choose albums",
		"choose albums to merge",
	}},
	{"site_name", []string{"a site name is 1 to 32 characters, without control characters"}},

	// files and playing
	{"store_offline", []string{"the storage location cannot be reached"}},
	{"file_missing", []string{
		"the file is not in the storage location",
		"no such file",
	}},
	{"file_replaced", []string{
		"another file is in its place now",
		"the file there is not the one the library read",
	}},
	{"store_auth", []string{"the storage location refused its keys or sign-in"}},
	{"store_full", []string{"not enough free space in the storage location"}},
	{"no_store", []string{
		"no such storage location",
		"no such storage location: {id}",
		"the storage location was removed",
		"storage locations are not available",
	}},
	{"store_source", []string{
		"this storage location is a source: Kanade does not write to it",
		"{name} is a source: Kanade does not write to it",
		"{name} is a source: its files are not Kanade's to move",
	}},
	{"stalled", []string{
		"it stopped sending or taking data",
		"google drive stopped sending or taking data",
	}},
	{"no_room", []string{
		"not enough staging space",
		"no staging room",
		"no staging room for the copy",
	}},
	{"no_room_ever", []string{"not enough staging space: {need} MB needed, more than the {limit} MB staging budget"}},
	{"no_room_now", []string{"not enough staging space: {used} MB in use or reserved, {need} MB more needed, budget {limit} MB"}},
	{"disk_reserve", []string{
		"the disk would drop below its free-space reserve",
		"the disk would drop below its free-space reserve ({gb} GB)",
	}},
	{"disk_full", []string{
		"the disk is nearly full; new uploads wait until space is freed",
		"the disk is nearly full; new downloads wait until space is freed",
		"paused: the disk is nearly full; it continues by itself once space is freed",
	}},
	{"waits_room", []string{"waiting for staging space: {error}"}},
	{"stream_expired", []string{"stream link expired or invalid"}},
	{"checksum_mismatch", []string{
		"the fetched copy does not match the storage location's checksum of it",
		"drive copy does not match the local file",
		"the stored copy is not the file ({more}); it was removed",
		"OneDrive's copy is not the file ({more}); it was removed",
	}},

	// storage locations
	{"store_name", []string{"a name of 1 to 60 characters is needed"}},
	{"folder_absolute", []string{"the folder must be an absolute path (starting with /)"}},
	{"folder_none", []string{"{path} does not exist; create it (or mount the NAS there) first"}},
	{"folder_file", []string{
		"{path} is not a folder",
		"{path} is a file, not a folder",
	}},
	{"folder_link", []string{"{path} is a symbolic link; add the folder it points to ({real})"}},
	{"folder_data", []string{
		"{path} holds Kanade's data folder ({data}); choose a folder of its own",
		"{path} is in Kanade's {what} folder, which is emptied as it works; choose another folder",
	}},
	{"folder_overlaps", []string{
		"{path} overlaps the folder of 「{name}」 ({other})",
		"{path} overlaps 「{name}」 ({other})",
	}},
	{"folder_write", []string{"cannot write to {path}: {error}"}},
	{"folder_read", []string{"cannot read {path}: {error}"}},
	{"folders_unread", []string{"some folders could not be read: {list}"}},
	{"bucket_name", []string{"the bucket's name is 3 to 63 lowercase letters, digits, dots and hyphens"}},
	{"bucket_none", []string{"the bucket {name} does not exist ({error})"}},
	{"bucket_refused", []string{"cannot use the bucket: {error}"}},
	{"bucket_endpoint", []string{"the endpoint must be a URL like https://<account ID>.r2.cloudflarestorage.com"}},
	{"bucket_keys", []string{"the access key ID and the secret access key are both needed"}},
	{"bucket_prefix", []string{"the folder {name} is not a plain path in the bucket"}},
	{"server_clock", []string{"the server's clock is off; set it right ({error})"}},
	{"store_busy", []string{
		"this storage location is being scanned or checked",
		"this source is being scanned already",
		"this storage location is being checked already",
	}},
	{"store_used", []string{
		"the library still keeps files in this storage location",
		"the library still keeps files in this storage location: {songs} songs and {others} covers or sidecars",
		"the library still keeps files in this storage location: {songs} songs and {others} covers or sidecars are in the folder chosen before",
	}},
	{"store_backups", []string{"the database backups go to this storage location: choose another place for them first"}},
	{"store_moving", []string{"files are being moved to this storage location: wait for the move to end, or cancel it"}},
	{"move_there", []string{
		"the files are there already",
		"nothing to move",
	}},
	{"move_going", []string{"the move is still going on"}},
	{"backup_place", []string{"copies can go to Google Drive or a managed storage location"}},
	{"backup_damaged", []string{"the copy is damaged: {error}"}},
	{"backups_off", []string{"backups are off"}},

	// Drive, OneDrive
	{"drive_off", []string{
		"google drive is not connected",
		"drive is not available",
	}},
	{"drive_client", []string{
		"no OAuth client configured",
		"client_id or client_secret missing",
	}},
	{"drive_expired", []string{"google authorization expired or was revoked"}},
	{"drive_scope", []string{"google did not grant Drive access; tick the Drive permission on the consent screen"}},
	{"drive_denied", []string{"authorization was not granted: {more}"}},
	{"drive_state", []string{
		"unknown or expired authorization state; start again",
		"callback has no code",
	}},
	{"drive_refresh", []string{"refresh access token: {error}"}},
	{"drive_no_checksum", []string{"Drive has not computed this file's checksum yet; retry in a while"}},
	{"paste_address", []string{"paste the whole address the browser ended on (it has code= and state=)"}},
	{"onedrive_off", []string{
		"OneDrive is not connected yet",
		"OneDrive is not connected yet: sign in and choose a folder",
	}},
	{"onedrive_state", []string{
		"unknown or expired sign-in; start again",
		"the sign-in brought back no code",
	}},
	{"onedrive_denied", []string{"the sign-in was not completed: access_denied{more}"}},
	{"onedrive_failed", []string{"the sign-in was not completed: {error}"}},
	{"onedrive_secret", []string{"the storage location refused its keys or sign-in: invalid_client: {more}"}},
	{"onedrive_scope", []string{
		"microsoft did not grant {more}; allow it on the consent screen",
		"microsoft gave no refresh token; the app must allow offline_access",
	}},
	{"onedrive_none", []string{"this account has no OneDrive to use ({error})"}},
	{"onedrive_other", []string{"this is another OneDrive than the one 「{name}」 is in ({who}); sign in with that account"}},
	{"onedrive_folder", []string{"the folder {name} is no longer in this OneDrive; choose it again"}},
	{"onedrive_client", []string{
		"the app's client ID and a client secret are both needed",
		"a client secret is needed",
	}},

	// downloads
	{"no_download", []string{"no such download"}},
	{"downloader_off", []string{"the downloader is not running"}},
	{"bad_state", []string{"not possible in the current state"}},
	{"download_kept", []string{"only a finished download that holds no files and has nothing to retry can be removed"}},
	{"download_exists", []string{
		"this {what} is already download #{id}",
		"this torrent is already download #{id}",
	}},
	{"download_other", []string{"its {what} is download #{id} now"}},
	{"link_kind", []string{"expected a magnet link, a .torrent or a web link to a file"}},
	{"torrent_bad", []string{
		"that is not a .torrent file",
		"not a torrent",
		"not a valid torrent",
		"the torrent has no info dictionary",
	}},
	{"torrent_big", []string{"the .torrent file is too large"}},
	{"link_page", []string{"the link opens a web page, not a file: use the link of the file itself (or of its .torrent)"}},
	{"link_type", []string{"{name} is not a file that can be imported: a direct download is an audio file or a .zip of them"}},
	{"link_size", []string{"the server does not say how large the file is, so no staging space can be set aside for it"}},
	{"link_http", []string{
		"the link answered HTTP {status}",
		"fetching the torrent: HTTP {status}",
		"the torrent link answered HTTP {status}",
	}},
	{"link_failed", []string{
		"fetching the link: {error}",
		"fetching the torrent: {error}",
	}},
	{"torrent_missing", []string{
		"the torrent of this download is missing",
		"the torrent of this download is missing; add it again from its link or file",
		"the torrent of this download is missing, and its link now gives a different torrent",
		"the torrent of this download is missing, and fetching it again failed: {error}",
	}},
	{"files_choose", []string{
		"choose at least one file, using indexes from the file list",
		"choose at least one file",
	}},
	{"files_done", []string{
		"nothing is left to download: every chosen file was imported, or the files were never chosen; add it again",
		"no file left to download",
	}},
	{"files_none", []string{"automatic selection: {error}; choose the files yourself"}},
	{"seed_nothing", []string{"no file to seed"}},
	{"collection_title", []string{"a collection needs a title"}},
	{"collection_empty", []string{"nothing of this download is in the library yet"}},
	{"task_lost", []string{"aria2 lost the task"}},
	{"metadata_failed", []string{
		"fetching the metadata failed: {error}",
		"metadata arrived but the torrent file is missing: {error}",
	}},
	{"import_retry", []string{
		"handing the files to the importer failed; trying again: {error}",
		"waiting to retry the import",
	}},
	{"seed_early", []string{"seeding stopped early to make room"}},
	{"seed_off", []string{"not seeding (settings)"}},
	{"seed_ratio", []string{"seeded to a share ratio of {ratio}"}},
	{"seed_hours", []string{"seeded for {hours} hours"}},
	{"fetching_lost", []string{"fetching {n} lost files again"}},

	// imports
	{"no_import", []string{"no such import"}},
	{"import_busy", []string{"the import is still busy"}},
	{"import_not_review", []string{"the import is not waiting for review"}},
	{"import_kept", []string{"only a finished import with every file saved, set aside or discarded can be removed"}},
	{"group_title", []string{"invalid change to the import plan: a new group needs an album name"}},
	{"not_audio", []string{
		"not a recognized audio file",
		"not a recognized audio format",
	}},
	{"format_unsupported", []string{"{format} ({codec}) is not supported: DSD and lossy formats other than MP3, AAC, Vorbis and Opus are skipped (D2)"}},
	{"cue_split", []string{"split into {count} songs by the CUE sheet"}},
	{"cue_times", []string{"the CUE sheet's track times do not fit the disc image"}},
	{"cue_other", []string{"the corrected CUE sheet cuts it differently"}},
	{"image_known", []string{"every song of this disc image is in the library already"}},
	{"image_uncut", []string{"its disc image could not be cut: {error}"}},
	{"image_damaged", []string{"the disc image does not match its own checksum: the file is damaged"}},
	{"converted_wrong", []string{
		"the split songs do not add up to the disc image; nothing was imported",
		"the FLAC does not decode to the same audio; the original is kept",
	}},
	{"converted_before", []string{"this file was converted and imported before"}},
	{"float_audio", []string{"floating-point audio cannot be stored losslessly in FLAC"}},
	{"convert_failed", []string{
		"conversion failed: {error}",
		"splitting failed: {error}",
		"cannot check the conversion: {error}",
		"cannot check the split: {error}",
	}},
	{"audio_unreadable", []string{
		"cannot read audio: {error}",
		"cannot read the disc image: {error}",
	}},
	{"no_room_convert", []string{
		"not enough staging space to split it: {error}",
		"not enough staging space to convert it: {error}",
		"not enough staging space to fetch it: {error}",
		"not enough staging space to fetch it from Drive: {error}",
	}},
	{"fetch_failed", []string{
		"cannot fetch it: {error}",
		"cannot fetch it from Drive: {error}",
		"cannot fetch the disc image from Drive: {error}",
	}},
	{"sidecar_big", []string{"larger than 16 MB: not a CUE sheet or rip log"}},
	{"sidecar_alone", []string{"no album was imported from this folder"}},
	{"image_copy", []string{"a copy of the cover another player made, not a scan"}},
	{"image_bad", []string{"not a JPEG, PNG, WebP, TIFF or BMP picture of at most 128 MB"}},
	{"file_gone_fetching", []string{"the file was gone: its download is fetching it again, then it is imported"}},
	{"file_gone", []string{
		"the file is gone and cannot be had again here",
		"nothing keeps a copy of it",
	}},
	{"file_changed", []string{
		"the file changed while it was being read; it is imported again on the next scan",
		"the file changed while it was being fetched; it is imported again on the next scan",
	}},
	{"file_changed_drive", []string{"the file changed in Drive while it was being read; retry to import the new version"}},
	{"upload_failed", []string{"upload: {error}"}},
	{"file_in_trash", []string{"this file was just moved to the trash; it is uploaded again on retry"}},
	{"zip_unpacked", []string{"its archive could not be unpacked: {error}"}},
	{"zip_bad", []string{
		"not a readable ZIP: {error}",
		"the entry is not the size its header says",
	}},
	{"zip_empty", []string{
		"the ZIP has no audio, cue, log, lyrics or image files",
		"no audio files found",
	}},
	{"zip_many", []string{"the ZIP has {n} entries; the limit is {limit}"}},
	{"zip_big", []string{
		"{name} is larger than {gb} GB",
		"{name} expands more than {times} times: not a music file",
	}},
	{"order_wait", []string{"waiting for the songs before it to be imported"}},

	// uploads
	{"upload_gone", []string{
		"no such upload",
		"nothing uploaded in this group",
	}},
	{"upload_importing", []string{
		"these files are being imported already",
		"this upload is being imported; cancel the import first",
	}},
	{"upload_going", []string{"{n} file(s) in this group are still uploading"}},
	{"upload_other", []string{"{name} was already started with another file"}},

	// feeds
	{"no_feed", []string{"no such source"}},
	{"feed_bad", []string{
		"not an RSS or Atom feed",
		"not an RSS or Atom feed: {error}",
	}},
	{"feed_http", []string{"the feed answered HTTP {status}"}},
	{"feed_url", []string{
		"the address must be an http or https URL",
		"the address is needed",
	}},
	{"feed_name", []string{"a name of up to 200 characters is needed"}},
	{"feed_rule", []string{"automatic download needs at least one include rule"}},
	{"feed_interval", []string{"the interval is {from} to {to} minutes"}},
	{"feed_site", []string{"{url} is not a site address like https://dl.example.org"}},
	{"feed_no_link", []string{"this item has no torrent or magnet link; open its page instead"}},
	{"feed_no_search", []string{"this source has no search"}},
	{"feed_search_url", []string{"the search address must have {mark} where the words go"}},
	{"feed_big", []string{"the feed is larger than {n} MB"}},
	{"feed_canceled", []string{"its download was canceled"}},
	{"check_running", []string{"a full check is already running"}},
	{"unreachable", []string{`Get "{url}": {error}`}},

	// other services
	{"mb_busy", []string{"MusicBrainz did not answer; try again in a minute"}},
	{"mb_none", []string{
		"not found in MusicBrainz",
		"not a MusicBrainz release ID",
	}},
	{"mb_failed", []string{
		"MusicBrainz release: {error}",
		"MusicBrainz search: {error}",
		"MusicBrainz: {error}",
	}},
	{"length_off", []string{"the length differs: {file} here, {theirs} in {source}"}},
	{"lengths_off", []string{"most songs differ in length: this may not be the album"}},
	{"vgmdb_bad", []string{
		"not an album read from VGMdb",
		"nothing to search for",
	}},
	{"vgmdb_cover", []string{
		"VGMdb cover: HTTP {status}",
		"the VGMdb cover is larger than 16 MB",
		"VGMdb's image host did not answer ({error})",
	}},
	{"lrclib_busy", []string{"LRCLIB did not answer; try again later"}},
	{"lrclib_none", []string{"LRCLIB has no such lyrics"}},
	{"lrclib_instrumental", []string{"LRCLIB has no words for it (instrumental)"}},
	{"lrclib_failed", []string{"LRCLIB: {error}"}},
	{"bgm_busy", []string{"Bangumi did not answer; try again in a minute"}},
	{"bgm_none", []string{
		"no such subject in Bangumi",
		"the album has no Bangumi subject",
	}},
	{"bgm_refused", []string{
		"Bangumi no longer accepts this link",
		"Bangumi 不再接受這個連結（授權過期或被撤銷），請重新連結。",
	}},
	{"bgm_unlinked", []string{"not linked to Bangumi"}},
	{"bgm_client", []string{"invalid: set the Bangumi application's App ID and App Secret first"}},
	{"bgm_not_music", []string{"this subject is not music: link an anime or a game as the album's work instead"}},
	{"bgm_tags", []string{
		"at most 10 tags",
		"a tag has no spaces and is at most 30 characters",
	}},
	{"bgm_comment", []string{"the comment is too long"}},
	{"discord_busy", []string{"Discord did not answer; try again in a minute"}},
	{"discord_refused", []string{
		"Discord no longer accepts this link",
		"Discord 不再接受這個連結（授權被撤銷或已失效），請重新連結。",
	}},
	{"discord_gateway", []string{
		"Discord no longer accepts this link: the gateway refuses it with renewed tokens too",
		"Discord 拒絕用這個連結更新狀態，換了新的授權也一樣：請確認應用程式的 Social SDK 仍然開著，再重新連結。",
	}},
	{"discord_unlinked", []string{"not linked to Discord"}},
	{"discord_client", []string{
		"invalid: set the Discord application's client ID and secret first",
		"invalid: the client ID is the number Discord's developer portal shows",
	}},
	{"link_expired", []string{"this link request is unknown or expired: start again from the settings page"}},
	{"device_busy", []string{"player not keeping up"}},

	// vocal analysis
	{"too_short", []string{"too short to tell"}},
	{"models_missing", []string{"the model files are not downloaded"}},
	{"models_wrong", []string{"the file is not the one expected (size or SHA-256)"}},
	{"decode_failed", []string{
		"decoding: {error}",
		"measuring loudness: {error}",
		"decoding {name}: {error}",
	}},
}
