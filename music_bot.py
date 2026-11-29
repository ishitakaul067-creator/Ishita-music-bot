"""
Telegram Music Bot  (private chat + Group Voice Chat)
- Music: SoundCloud + YouTube (yt-dlp) + free music from Jamendo (https://developer.jamendo.com)
- Private chat: search, playlist, autoplay (audio files bhejta hai)
- Group VC: /play, controls (play/pause/skip/stop), queue, playlist, trending
- Hidden owner-only controls: /promo /setchannel /setowner /setgc /settings /stats

Railway Variables (secrets kabhi code mein mat likho):
  BOT_TOKEN, JAMENDO_ID, OWNER_ID
  VC ke liye: API_ID, API_HASH, SESSION_STRING (assistant account)
Agar VC wale variables set nahi hain to VC band rehta hai aur baaki bot waise hi chalta hai.
"""
import asyncio
import functools
import html
import os
import random
import re
import sqlite3
import time
import traceback

import httpx
import yt_dlp
from telegram import (
    BotCommand,
    BotCommandScopeChat,
    InlineKeyboardButton,
    InlineKeyboardMarkup,
    Update,
)
from telegram.error import ChatMigrated, Forbidden, RetryAfter
from telegram.ext import (
    Application,
    CallbackQueryHandler,
    ChatMemberHandler,
    CommandHandler,
    ContextTypes,
    MessageHandler,
    filters,
)

BOT_TOKEN = os.getenv("BOT_TOKEN", "")
if not BOT_TOKEN:
    raise SystemExit("BOT_TOKEN variable Railway me add nahi hai!")
JAMENDO_ID = os.getenv("JAMENDO_ID", "")
# /play kis order mein dhoondhe. Comma se alag karo, jaise: soundcloud,youtube,jamendo (default yahi)
ALL_SOURCES = ["soundcloud", "youtube", "jamendo"]
_pref = [x.strip() for x in os.getenv("MUSIC_SOURCE", "").lower().split(",")]
SOURCE_ORDER = list(dict.fromkeys([x for x in _pref if x in ALL_SOURCES] + ALL_SOURCES))
SOURCE_LABELS = {"soundcloud": "SoundCloud", "youtube": "YouTube", "jamendo": "Jamendo"}
OWNER_ID = int(os.getenv("OWNER_ID") or "8986750244")  # tera numeric Telegram ID

# --- Group VC (assistant account) ---
API_ID = int(os.getenv("API_ID") or "0")  # my.telegram.org se
API_HASH = os.getenv("API_HASH", "")
SESSION_STRING = os.getenv("SESSION_STRING", "")  # make_session.py se milega
VC_ENABLED = bool(API_ID and API_HASH and SESSION_STRING)
VC_ERROR = ""  # VC start na ho to asli wajah yahan aati hai

DEFAULTS = {
    "owner_username": os.getenv("OWNER_USERNAME", "eeshuu"),  # bina @ ke
    "channel_link": os.getenv("CHANNEL_LINK", "https://t.me/+8QQ3OerAPQtlMTVl"),
    "gc_link": os.getenv("GC_LINK", "https://t.me/+BBW_Df33EmM0YWI1"),
}

DB_PATH = os.getenv("DB_PATH", "bot.db")  # hosting par volume mein rakho, jaise /data/bot.db
db = sqlite3.connect(DB_PATH, check_same_thread=False)
db.executescript(
    """
    CREATE TABLE IF NOT EXISTS settings(
        key TEXT PRIMARY KEY, value TEXT);
    CREATE TABLE IF NOT EXISTS users(
        user_id INTEGER PRIMARY KEY, promo_ok INTEGER DEFAULT 1);
    CREATE TABLE IF NOT EXISTS groups(
        chat_id INTEGER PRIMARY KEY, title TEXT, promo_ok INTEGER DEFAULT 1);
    CREATE TABLE IF NOT EXISTS searches(
        user_id INTEGER, query TEXT, ts REAL);
    CREATE TABLE IF NOT EXISTS playlist(
        user_id INTEGER, track_id TEXT, name TEXT, artist TEXT,
        PRIMARY KEY(user_id, track_id));
    """
)

# VC objects run() mein banate hain (jab event loop chal raha ho)
assistant = None
calls = None
MediaStream = None
assistant_id = None  # assistant account ka user id (run() mein set hota hai)
assistant_in = set()  # jin groups mein assistant pakka maujood hai
vc_state = {}  # chat_id -> {queue, now, who, dur, started, elapsed, paused, timer, gen, msg_id}


# ---------- helpers ----------
def get_setting(key):
    row = db.execute("SELECT value FROM settings WHERE key=?", (key,)).fetchone()
    return row[0] if row else DEFAULTS[key]


def put_setting(key, value):
    db.execute("INSERT OR REPLACE INTO settings VALUES (?,?)", (key, value))
    db.commit()


def register(user_id):
    db.execute("INSERT OR IGNORE INTO users(user_id) VALUES (?)", (user_id,))
    db.commit()


def register_group(chat):
    """Jis group mein bot hai use yaad rakho (promotion ke liye)."""
    if chat.type in ("group", "supergroup"):
        db.execute(
            "INSERT INTO groups(chat_id, title) VALUES (?,?) "
            "ON CONFLICT(chat_id) DO UPDATE SET title=excluded.title",
            (chat.id, chat.title or ""),
        )
        db.commit()


def normalize_tg_link(raw):
    """@name, name, t.me/name ya https://t.me/... ko proper link banata hai."""
    raw = raw.strip()
    if raw.startswith("@"):
        raw = raw[1:]
    if re.fullmatch(r"[A-Za-z0-9_]{5,32}", raw):
        return f"https://t.me/{raw}"
    if raw.startswith(("t.me/", "telegram.me/")):
        raw = "https://" + raw
    if re.match(r"https://(t\.me|telegram\.me)/\S+$", raw):
        return raw
    return None


def owner_only(fn):
    """Sirf OWNER_ID chala sakta hai. Baaki logon ko koi jawab nahi jata (hidden)."""

    @functools.wraps(fn)
    async def wrapper(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
        user = update.effective_user
        if OWNER_ID and user and user.id == OWNER_ID:
            return await fn(update, ctx)

    return wrapper


def arg_text(update: Update):
    return update.message.text.partition(" ")[2].strip()


def fmt(sec):
    sec = int(sec)
    return f"{sec // 60}:{sec % 60:02d}"


async def jamendo(**params):
    params.update(client_id=JAMENDO_ID, format="json", audioformat="mp32")
    async with httpx.AsyncClient(timeout=15) as client:
        r = await client.get("https://api.jamendo.com/v3.0/tracks/", params=params)
    data = r.json()
    hdr = data.get("headers") or {}
    jamendo.last_error = hdr.get("error_message") if hdr.get("status") == "failed" else None
    return data.get("results", [])


jamendo.last_error = None


def _ydl_extract(target, prefix):
    """yt-dlp se gaana dhoondho aur seedha audio stream URL lo (YouTube ya SoundCloud)."""
    opts = {
        "format": "bestaudio/best",
        "noplaylist": True,
        "quiet": True,
        "no_warnings": True,
        "skip_download": True,
    }
    with yt_dlp.YoutubeDL(opts) as ydl:
        info = ydl.extract_info(target, download=False)
    if info and info.get("entries"):
        info = next((e for e in info["entries"] if e), None)
    if not info or not info.get("url"):
        return None
    return {
        "id": f"{prefix}_{info['id']}",
        "name": info.get("title") or "Unknown",
        "artist_name": info.get("uploader") or info.get("channel") or "Unknown",
        "audio": info["url"],
        "duration": info.get("duration") or 240,
    }


async def _run_ydl(target, prefix):
    loop = asyncio.get_running_loop()
    return await asyncio.wait_for(loop.run_in_executor(None, _ydl_extract, target, prefix), timeout=60)


async def youtube_track(query):
    target = query if query.startswith("http") else f"ytsearch1:{query}"
    return await _run_ydl(target, "yt")


async def soundcloud_track(query):
    return await _run_ydl(f"scsearch1:{query}", "sc")


async def find_track(query):
    """Gaana dhoondho (SOURCE_ORDER ke hisab se, ek fail ho to agla).
    Return: (track ya None, wajah ki list)"""
    errors = []
    for src in SOURCE_ORDER:
        track = None
        label = SOURCE_LABELS[src]
        try:
            if src == "soundcloud":
                track = await soundcloud_track(query)
            elif src == "youtube":
                track = await youtube_track(query)
            elif not JAMENDO_ID:
                errors.append("Jamendo: JAMENDO_ID variable set nahi hai")
                continue
            else:
                found = await jamendo(search=query, limit=1)
                track = found[0] if found else None
                if not track and jamendo.last_error:
                    errors.append(f"Jamendo: {jamendo.last_error}")
                    continue
            if not track:
                errors.append(f"{label}: koi result nahi")
        except Exception as e:
            print(f"{src} search fail hua:", flush=True)
            traceback.print_exc()
            msg = str(e)
            if "Sign in to confirm" in msg:
                msg = "YouTube ne bot check laga diya (Railway ka IP block)"
            errors.append(f"{label}: {type(e).__name__}: {msg[:160]}")
        if track:
            return track, errors
    return None, errors


def brand_row():
    return [
        InlineKeyboardButton("👤 Owner", url=f"https://t.me/{get_setting('owner_username')}"),
        InlineKeyboardButton("📢 Official Channel", url=get_setting("channel_link")),
    ]


def track_keyboard(track_id):
    return InlineKeyboardMarkup(
        [
            [
                InlineKeyboardButton("➕ Playlist", callback_data=f"add:{track_id}"),
                InlineKeyboardButton("▶️ Autoplay", callback_data="auto"),
            ],
            brand_row(),
        ]
    )


async def send_track(chat_id, ctx, track):
    await ctx.bot.send_audio(
        chat_id=chat_id,
        audio=track["audio"],
        title=track["name"],
        performer=track["artist_name"],
        reply_markup=track_keyboard(track["id"]),
    )


async def do_autoplay(chat_id, user_id, ctx):
    rows = db.execute(
        "SELECT query FROM searches WHERE user_id=? ORDER BY ts DESC LIMIT 5", (user_id,)
    ).fetchall()
    if not rows:
        await ctx.bot.send_message(chat_id, "Pehle kuch search karo, phir autoplay chalega 🙂")
        return
    query = random.choice(rows)[0]
    results = await jamendo(search=query, limit=20)
    if not results:
        results = await jamendo(order="popularity_week", limit=20)
    if not results:
        await ctx.bot.send_message(chat_id, "Abhi koi gaana nahi mila, dobara try karo.")
        return
    await send_track(chat_id, ctx, random.choice(results))


# ---------- user commands (private chat) ----------
def welcome_text(first_name, bot_name):
    n = html.escape(first_name or "dost")
    b = html.escape(bot_name or "Music Bot")
    return (
        f"🌸 <b>Heyyy {n}!</b> 🌸\n\n"
        f"🎀 <b>{b}</b> 🎀\n"
        "<i>tumhare group ka pyaara sa DJ ✨</i>\n\n"
        "<blockquote><b>🎧 Mere saath kya milega?</b>\n"
        "🎶 Voice chat mein dil khush kar dene wale gaane\n"
        "🆓 Bilkul free music\n"
        "🌈 Tumhari pasand ke hisab se autoplay</blockquote>\n"
        "<blockquote><b>🎛 Tumhare control mein</b>\n"
        "⏯ Pause • Resume • Skip • Stop\n"
        "📜 Queue dekho\n"
        "💖 Apni khud ki playlist</blockquote>\n\n"
        "🌙 <i>Chalo, koi pyaara sa gaana lagate hain...</i>\n"
        "👇 <b>Neeche se shuru karo!</b> ✨"
    )


def welcome_keyboard(bot_username):
    add_url = (
        f"https://t.me/{bot_username}?startgroup=true"
        "&admin=delete_messages+invite_users+manage_video_chats"
    )
    return InlineKeyboardMarkup(
        [
            [InlineKeyboardButton("➕ Mujhe Group Mein Add Karo", url=add_url)],
            [
                InlineKeyboardButton("📖 Help", callback_data="help:main"),
                InlineKeyboardButton("👥 Community", url=get_setting("gc_link")),
            ],
            [
                InlineKeyboardButton("🛟 Support", url=f"https://t.me/{get_setting('owner_username')}"),
                InlineKeyboardButton("📣 Updates", url=get_setting("channel_link")),
            ],
            [
                InlineKeyboardButton("🔥 Trending", callback_data="trending"),
                InlineKeyboardButton("💿 Meri Playlist", callback_data="myplaylist"),
            ],
        ]
    )


HELP_TEXT = (
    "📖 <b>Help &amp; Commands</b>\n\n"
    "<blockquote><b>🎙 Group VC (group mein)</b>\n"
    "/play gaane ka naam - gaana chalao\n"
    "/play - menu (playlist / trending)\n"
    "/pause /resume /skip /stop - controls\n"
    "/queue - queue dekho</blockquote>\n"
    "<blockquote><b>🎵 DM mein</b>\n"
    "Gaane ka naam likho - search\n"
    "/playlist - meri playlist\n"
    "/autoplay - meri searches ke hisab se gaana\n"
    "/clearplaylist - playlist saaf\n"
    "/clearhistory - search history delete</blockquote>\n\n"
    "<b>Group mein kaise chalayein:</b>\n"
    "1) ➕ Add Me To Your Group, bot ko admin banao (Invite Users permission ke saath)\n"
    "2) Group mein VC start karo\n"
    "3) /play likho 🎶 (assistant khud join ho jayega)"
)


def help_keyboard():
    return InlineKeyboardMarkup([[InlineKeyboardButton("🔙 Back", callback_data="help:back")]])


async def start(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    if update.effective_chat.type != "private":
        register_group(update.effective_chat)
        await update.message.reply_text(
            "🎙 VC mein gaana chalane ke liye /play gaane ka naam likho. Help ke liye mujhe DM karo."
        )
        return
    register(update.effective_user.id)
    await update.message.reply_text(
        welcome_text(update.effective_user.first_name, ctx.bot.first_name),
        parse_mode="HTML",
        reply_markup=welcome_keyboard(ctx.bot.username),
    )


async def help_cmd(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    await update.message.reply_text(HELP_TEXT, parse_mode="HTML", reply_markup=help_keyboard())


async def on_help_button(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    q = update.callback_query
    await q.answer()
    if q.data == "help:main":
        text, markup = HELP_TEXT, help_keyboard()
    else:
        text = welcome_text(q.from_user.first_name, ctx.bot.first_name)
        markup = welcome_keyboard(ctx.bot.username)
    try:
        await q.edit_message_text(text, parse_mode="HTML", reply_markup=markup)
    except Exception:
        pass


async def on_text(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    query = update.message.text.strip()
    uid = update.effective_user.id
    register(uid)
    db.execute("INSERT INTO searches VALUES (?,?,?)", (uid, query, time.time()))
    db.commit()
    results = await jamendo(search=query, limit=5)
    if not results:
        await update.message.reply_text("Kuch nahi mila. Doosra naam try karo.")
        return
    buttons = [
        [InlineKeyboardButton(f"🎵 {t['name']} - {t['artist_name']}"[:60], callback_data=f"play:{t['id']}")]
        for t in results
    ]
    await update.message.reply_text("Yeh mile:", reply_markup=InlineKeyboardMarkup(buttons))


async def on_button(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    q = update.callback_query
    uid = q.from_user.id
    chat_id = q.message.chat_id
    action, _, value = q.data.partition(":")

    if action == "add":
        tracks = await jamendo(id=value)
        if tracks:
            t = tracks[0]
            db.execute(
                "INSERT OR IGNORE INTO playlist VALUES (?,?,?,?)",
                (uid, t["id"], t["name"], t["artist_name"]),
            )
            db.commit()
        await q.answer("Playlist mein add ho gaya ✅")
        return

    await q.answer()
    if action == "play":
        if value.startswith(("yt_", "sc_")):
            await ctx.bot.send_message(chat_id, "Ye gaana sirf group VC mein chalta hai. Group mein /play use karo.")
            return
        tracks = await jamendo(id=value)
        if tracks:
            await send_track(chat_id, ctx, tracks[0])
    elif action == "auto":
        await do_autoplay(chat_id, uid, ctx)
    elif action == "trending":
        results = await jamendo(order="popularity_week", limit=5)
        if not results:
            await ctx.bot.send_message(chat_id, "Abhi trending gaane nahi mile, thodi der baad try karo.")
            return
        buttons = [
            [InlineKeyboardButton(f"🎵 {t['name']} - {t['artist_name']}"[:60], callback_data=f"play:{t['id']}")]
            for t in results
        ]
        await ctx.bot.send_message(chat_id, "🔥 Is hafte ke trending:", reply_markup=InlineKeyboardMarkup(buttons))
    elif action == "myplaylist":
        rows = db.execute("SELECT track_id, name, artist FROM playlist WHERE user_id=?", (uid,)).fetchall()
        if not rows:
            await ctx.bot.send_message(chat_id, "Playlist khali hai. Gaane ke neeche ➕ dabao.")
            return
        buttons = [
            [InlineKeyboardButton(f"🎵 {n} - {a}"[:60], callback_data=f"play:{tid}")]
            for tid, n, a in rows
        ]
        await ctx.bot.send_message(chat_id, "📂 Teri playlist:", reply_markup=InlineKeyboardMarkup(buttons))


async def playlist(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    rows = db.execute(
        "SELECT track_id, name, artist FROM playlist WHERE user_id=?", (update.effective_user.id,)
    ).fetchall()
    if not rows:
        await update.message.reply_text("Playlist khali hai. Gaane ke neeche ➕ dabao.")
        return
    buttons = [
        [InlineKeyboardButton(f"🎵 {n} - {a}"[:60], callback_data=f"play:{tid}")]
        for tid, n, a in rows
    ]
    await update.message.reply_text("📂 Teri playlist:", reply_markup=InlineKeyboardMarkup(buttons))


async def autoplay_cmd(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    await do_autoplay(update.effective_chat.id, update.effective_user.id, ctx)


async def clear_playlist(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    db.execute("DELETE FROM playlist WHERE user_id=?", (update.effective_user.id,))
    db.commit()
    await update.message.reply_text("Playlist saaf ho gayi.")


async def clear_history(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    db.execute("DELETE FROM searches WHERE user_id=?", (update.effective_user.id,))
    db.commit()
    await update.message.reply_text("Search history delete ho gayi.")


async def set_promo(update: Update, ctx: ContextTypes.DEFAULT_TYPE, value):
    chat, user = update.effective_chat, update.effective_user
    if chat.type == "private":
        register(user.id)
        db.execute("UPDATE users SET promo_ok=? WHERE user_id=?", (value, user.id))
    else:
        member = await ctx.bot.get_chat_member(chat.id, user.id)
        if member.status not in ("administrator", "creator"):
            await update.message.reply_text("Sirf group admin ye kar sakta hai.")
            return
        register_group(chat)
        db.execute("UPDATE groups SET promo_ok=? WHERE chat_id=?", (value, chat.id))
    db.commit()
    await update.message.reply_text("Theek hai ✅" if value == 0 else "Promo messages dobara chalu ✅")


async def mute_promo(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    await set_promo(update, ctx, 0)


async def unmute_promo(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    await set_promo(update, ctx, 1)


async def on_my_chat_member(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    """Bot kisi group mein add ya remove hua."""
    m = update.my_chat_member
    if m.chat.type not in ("group", "supergroup"):
        return
    if m.new_chat_member.status in ("member", "administrator"):
        register_group(m.chat)
    elif m.new_chat_member.status in ("left", "kicked"):
        db.execute("DELETE FROM groups WHERE chat_id=?", (m.chat.id,))
        db.commit()


# ---------- GROUP VOICE CHAT ----------
async def playlist_tracks(user_id):
    rows = db.execute("SELECT track_id, name, artist FROM playlist WHERE user_id=? LIMIT 20", (user_id,)).fetchall()

    async def one(tid, name, artist):
        if tid.startswith("yt_"):
            t = await youtube_track(f"https://www.youtube.com/watch?v={tid[3:]}")
            return [t] if t else []
        if tid.startswith("sc_"):
            t = await soundcloud_track(f"{name} {artist}")
            return [t] if t else []
        return await jamendo(id=tid)

    found = await asyncio.gather(*[one(*r) for r in rows], return_exceptions=True)
    return [f[0] for f in found if isinstance(f, list) and f]


def elapsed(st):
    e = st["elapsed"]
    if not st["paused"]:
        e += time.time() - st["started"]
    return min(e, st["dur"])


def vc_card_text(st):
    t = st["now"]
    return (
        "🎧 Now Streaming\n\n"
        f"🎶 {t['name']} - {t['artist_name']}\n\n"
        f"○ Requested by: {st['who']}\n"
        f"○ Duration: {fmt(st['dur'])}\n"
        f"○ Queue: {len(st['queue'])} gaane baaki"
    )


def vc_keyboard(st):
    dur = st["dur"] or 1
    e = elapsed(st)
    pos = min(10, int(10 * e / dur))
    bar = "─" * pos + "❄️" + "─" * (10 - pos)
    return InlineKeyboardMarkup(
        [
            [
                InlineKeyboardButton("▶️", callback_data="vc:resume"),
                InlineKeyboardButton("⏸", callback_data="vc:pause"),
                InlineKeyboardButton("⏭", callback_data="vc:skip"),
                InlineKeyboardButton("⏹", callback_data="vc:stop"),
            ],
            [InlineKeyboardButton(f"{fmt(e)} {bar} {fmt(st['dur'])}", callback_data="vc:time")],
            [InlineKeyboardButton("✨ Add to playlist ✨", callback_data="vc:add")],
            brand_row(),
        ]
    )


async def refresh_card(chat_id, bot, st):
    try:
        await bot.edit_message_reply_markup(chat_id, st["msg_id"], reply_markup=vc_keyboard(st))
    except Exception:
        pass  # "message not modified" jaise errors ignore


async def _timer(chat_id, bot, gen, seconds):
    """Gaana khatam hone tak intezar, har 20 sec progress bar update, phir agla gaana."""
    end = time.time() + seconds
    while time.time() < end:
        await asyncio.sleep(min(20, max(0.5, end - time.time())))
        st = vc_state.get(chat_id)
        if not st or st["gen"] != gen:
            return
        if time.time() < end and not st["paused"]:
            await refresh_card(chat_id, bot, st)
    st = vc_state.get(chat_id)
    if st and st["gen"] == gen:
        st["timer"] = None  # khud ko cancel hone se bachane ke liye
        await vc_next(chat_id, bot)


def schedule(chat_id, bot, seconds):
    st = vc_state[chat_id]
    if st.get("timer"):
        st["timer"].cancel()
    st["gen"] += 1
    st["timer"] = asyncio.create_task(_timer(chat_id, bot, st["gen"], seconds))


class AssistantError(Exception):
    """Assistant ko group mein bulane mein dikkat (message seedha user ko dikhta hai)."""


async def ensure_assistant(chat_id, bot, force=False):
    """Assistant group mein na ho to bot invite link banata hai aur assistant use se join kar leta hai."""
    if chat_id in assistant_in or not assistant_id:
        return
    if not force:
        try:
            m = await bot.get_chat_member(chat_id, assistant_id)
        except Exception:
            return  # bot ko pata nahi chala, seedha play try karte hain
        if m.status in ("member", "administrator", "creator", "restricted"):
            assistant_in.add(chat_id)
            return

    await bot.send_message(chat_id, "⏳ Assistant account group mein nahi tha, use bula raha hoon...")
    try:
        try:  # agar assistant ban tha to ban hata do
            await bot.unban_chat_member(chat_id, assistant_id, only_if_banned=True)
        except Exception:
            pass
        # nayi 1-use link (10 min), group ki purani invite link revoke nahi hoti
        link = await bot.create_chat_invite_link(chat_id, member_limit=1, expire_date=int(time.time()) + 600)
        invite_hash = link.invite_link.rstrip("/").rsplit("/", 1)[-1].lstrip("+")
        from telethon.tl.functions.messages import ImportChatInviteRequest

        try:
            await assistant(ImportChatInviteRequest(invite_hash))
        except Exception as e:
            if type(e).__name__ != "UserAlreadyParticipantError":
                raise
        await asyncio.sleep(1)
        await assistant.get_dialogs(limit=20)  # naya group assistant ke cache mein aa jaye
        assistant_in.add(chat_id)
    except Exception as e:
        traceback.print_exc()
        if type(e).__name__ == "InviteRequestSentError":
            raise AssistantError("Assistant ki join request group mein gayi hai. Admin approve kare, phir /play likho.")
        raise AssistantError(
            f"Assistant ko group mein nahi la paya ({type(e).__name__}).\n\n"
            "Mujhe admin banao aur 'Invite Users' permission do, ya assistant account ko khud group mein add karo."
        )


async def play_stream(chat_id, bot, url):
    await ensure_assistant(chat_id, bot)
    try:
        await calls.play(chat_id, MediaStream(url))
    except ValueError:
        # assistant ko group ki pehchaan nahi (group mein nahi ya cache khaali): bula ke dobara try
        await ensure_assistant(chat_id, bot, force=True)
        await calls.play(chat_id, MediaStream(url))


async def vc_play_track(chat_id, bot, track, who):
    st = vc_state[chat_id]
    try:
        await play_stream(chat_id, bot, track["audio"])
    except Exception as e:
        traceback.print_exc()
        assistant_in.discard(chat_id)
        if isinstance(e, AssistantError):
            text = f"❌ {e}"
        else:
            text = (
                f"❌ VC mein play nahi ho paya ({type(e).__name__}: {str(e)[:150]}).\n\n"
                "Check karo: 1) group mein VC start hai? 2) mujhe admin banaya hai (Invite Users permission ke saath)?"
            )
        await bot.send_message(chat_id, text)
        return False
    dur = int(float(track.get("duration") or 240))
    st.update(now=track, who=who, dur=dur, started=time.time(), elapsed=0, paused=False)
    old = st.get("msg_id")
    msg = await bot.send_message(chat_id, vc_card_text(st), reply_markup=vc_keyboard(st))
    st["msg_id"] = msg.message_id
    if old:
        try:
            await bot.delete_message(chat_id, old)
        except Exception:
            pass
    schedule(chat_id, bot, dur + 1)
    return True


async def vc_enqueue(chat_id, bot, tracks, who):
    st = vc_state.get(chat_id)
    if st and st.get("now"):
        for t in tracks:
            st["queue"].append((t, who))
        extra = f" (+{len(tracks) - 1} aur)" if len(tracks) > 1 else ""
        await bot.send_message(chat_id, f"➕ Queue mein add: {tracks[0]['name']}{extra}")
        return
    vc_state[chat_id] = st = {
        "queue": [(t, who) for t in tracks[1:]],
        "now": None, "who": who, "dur": 0, "started": 0, "elapsed": 0,
        "paused": False, "timer": None, "gen": 0, "msg_id": None,
    }
    if not await vc_play_track(chat_id, bot, tracks[0], who):
        vc_state.pop(chat_id, None)


async def vc_next(chat_id, bot):
    st = vc_state.get(chat_id)
    if not st:
        return
    if st.get("timer"):
        st["timer"].cancel()
        st["timer"] = None
    while st["queue"]:
        track, who = st["queue"].pop(0)
        if await vc_play_track(chat_id, bot, track, who):
            return
    await vc_stop(chat_id, bot, "Queue khatam ho gayi ✅")


async def vc_stop(chat_id, bot, announce=None):
    st = vc_state.pop(chat_id, None)
    if st and st.get("timer"):
        st["timer"].cancel()
    try:
        await calls.leave_call(chat_id)
    except Exception:
        pass
    if st and st.get("msg_id"):
        try:
            await bot.delete_message(chat_id, st["msg_id"])
        except Exception:
            pass
    if announce:
        await bot.send_message(chat_id, announce)


async def vc_pause(chat_id, bot):
    st = vc_state[chat_id]
    if st["paused"]:
        return
    await calls.pause(chat_id)
    st["elapsed"] += time.time() - st["started"]
    st["paused"] = True
    if st.get("timer"):
        st["timer"].cancel()
        st["timer"] = None
    st["gen"] += 1
    await refresh_card(chat_id, bot, st)


async def vc_resume(chat_id, bot):
    st = vc_state[chat_id]
    if not st["paused"]:
        return
    await calls.resume(chat_id)
    st["started"] = time.time()
    st["paused"] = False
    schedule(chat_id, bot, max(1, st["dur"] - st["elapsed"]) + 1)
    await refresh_card(chat_id, bot, st)


async def vc_guard(update: Update):
    if not VC_ENABLED:
        if API_ID and API_HASH and SESSION_STRING:
            msg = "VC abhi start nahi ho paya. Owner ko bot ke logs check karne honge."
        else:
            msg = "VC abhi chalu nahi hai. Owner ko API_ID, API_HASH aur SESSION_STRING set karne honge."
        await update.message.reply_text(msg)
        return False
    if update.effective_chat.type == "private":
        await update.message.reply_text("Ye command group mein use karo, jahan VC chal raha ho.")
        return False
    register_group(update.effective_chat)
    return True


def play_menu():
    return InlineKeyboardMarkup(
        [
            [
                InlineKeyboardButton("▶️ Play your playlist", callback_data="vc:myplaylist"),
                InlineKeyboardButton("🔥 Play trending", callback_data="vc:trending"),
            ]
        ]
    )


async def play_cmd(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    if not await vc_guard(update):
        return
    chat_id = update.effective_chat.id
    query = arg_text(update)
    if not query:
        await update.message.reply_text(
            "🎧 What should I play?\n\nSend /play song name, or pick one below.",
            reply_markup=play_menu(),
        )
        return
    uid = update.effective_user.id
    db.execute("INSERT INTO searches VALUES (?,?,?)", (uid, query, time.time()))
    db.commit()
    await ctx.bot.send_chat_action(chat_id, "typing")
    track, errors = await find_track(query)
    if not track:
        text = "Kuch nahi mila. Doosra naam ya artist try karo."
        if update.effective_user.id == OWNER_ID and errors:
            text += "\n\n🔧 Owner ke liye wajah:\n" + "\n".join(errors)
        await update.message.reply_text(text)
        return
    await vc_enqueue(chat_id, ctx.bot, [track], update.effective_user.first_name)


async def vc_control_cmd(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    if not await vc_guard(update):
        return
    chat_id = update.effective_chat.id
    cmd = update.message.text.split()[0].lstrip("/").split("@")[0].lower()
    st = vc_state.get(chat_id)
    if not st or not st.get("now"):
        await update.message.reply_text("Abhi VC mein kuch nahi chal raha. /play likho.")
        return
    try:
        if cmd == "pause":
            await vc_pause(chat_id, ctx.bot)
            await update.message.reply_text("⏸ Pause kar diya")
        elif cmd == "resume":
            await vc_resume(chat_id, ctx.bot)
            await update.message.reply_text("▶️ Dobara chalu")
        elif cmd == "skip":
            await vc_next(chat_id, ctx.bot)
        elif cmd == "stop":
            await vc_stop(chat_id, ctx.bot, "⏹ Band kar diya")
        elif cmd == "queue":
            lines = [f"🎶 Abhi: {st['now']['name']} - {st['now']['artist_name']}"]
            lines += [f"{i}. {t['name']} - {t['artist_name']}" for i, (t, _) in enumerate(st["queue"][:10], 1)]
            await update.message.reply_text("\n".join(lines))
    except Exception as e:
        await update.message.reply_text(f"Error: {type(e).__name__}")


async def on_vc_button(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    q = update.callback_query
    chat_id = q.message.chat_id
    uid = q.from_user.id
    who = q.from_user.first_name
    action = q.data.split(":", 1)[1]

    if action in ("trending", "myplaylist"):
        if not VC_ENABLED:
            await q.answer("VC chalu nahi hai", show_alert=True)
            return
        if action == "trending":
            tracks = await jamendo(order="popularity_week", limit=10)
        else:
            tracks = await playlist_tracks(uid)
        if not tracks:
            await q.answer("Koi gaana nahi mila" if action == "trending" else "Teri playlist khali hai", show_alert=True)
            return
        await q.answer()
        await vc_enqueue(chat_id, ctx.bot, tracks, who)
        return

    st = vc_state.get(chat_id)
    if not st or not st.get("now"):
        await q.answer("Abhi kuch nahi chal raha", show_alert=True)
        return
    try:
        if action == "pause":
            await q.answer("⏸ Pause")
            await vc_pause(chat_id, ctx.bot)
        elif action == "resume":
            await q.answer("▶️ Resume")
            await vc_resume(chat_id, ctx.bot)
        elif action == "skip":
            await q.answer("⏭ Skip")
            await vc_next(chat_id, ctx.bot)
        elif action == "stop":
            await q.answer("⏹ Stop")
            await vc_stop(chat_id, ctx.bot)
        elif action == "time":
            await q.answer(f"⏱ {fmt(elapsed(st))} / {fmt(st['dur'])}")
        elif action == "add":
            t = st["now"]
            db.execute(
                "INSERT OR IGNORE INTO playlist VALUES (?,?,?,?)",
                (uid, str(t["id"]), t["name"], t["artist_name"]),
            )
            db.commit()
            await q.answer("Teri playlist mein add ho gaya ✅")
    except Exception as e:
        await ctx.bot.send_message(chat_id, f"Error: {type(e).__name__}")


# ---------- hidden owner commands ----------
PROMO_TARGETS = ("all", "users", "groups")


def promo_counts():
    u = db.execute("SELECT COUNT(*) FROM users WHERE promo_ok=1").fetchone()[0]
    g = db.execute("SELECT COUNT(*) FROM groups WHERE promo_ok=1").fetchone()[0]
    return u, g


@owner_only
async def promo(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    """/promo [users|groups|all] <message> -> pehle preview, phir ✅ dabane par bhejta hai."""
    text = arg_text(update)
    target = "all"
    first, _, rest = text.partition(" ")
    if first.lower() in PROMO_TARGETS:
        target, text = first.lower(), rest.strip()
    if not text:
        await update.message.reply_text(
            "Aise likho:\n"
            "/promo Tumhara message  (users + groups dono)\n"
            "/promo users Tumhara message  (sirf DM)\n"
            "/promo groups Tumhara message  (sirf groups)"
        )
        return
    ctx.bot_data["promo_pending"] = {"text": text, "target": target}
    u, g = promo_counts()
    to = {"all": f"{u} users + {g} groups", "users": f"{u} users", "groups": f"{g} groups"}[target]
    await update.message.reply_text(
        f"📣 Preview ({to} ko jayega):\n\n{text}\n\nBhejun?",
        reply_markup=InlineKeyboardMarkup(
            [
                [
                    InlineKeyboardButton("✅ Bhejo", callback_data="promo:send"),
                    InlineKeyboardButton("❌ Cancel", callback_data="promo:cancel"),
                ]
            ]
        ),
    )


async def run_broadcast(bot, owner_chat, pending):
    """Background mein chalta hai, taake bot baaki kaam karta rahe."""
    text, target = pending["text"], pending["target"]
    jobs = []
    if target in ("all", "users"):
        jobs += [(r[0], "user") for r in db.execute("SELECT user_id FROM users WHERE promo_ok=1")]
    if target in ("all", "groups"):
        jobs += [(r[0], "group") for r in db.execute("SELECT chat_id FROM groups WHERE promo_ok=1")]
    markup = InlineKeyboardMarkup([[InlineKeyboardButton("👥 Group Join Karo", url=get_setting("gc_link"))]])
    ok = {"user": 0, "group": 0}
    bad = {"user": 0, "group": 0}
    try:
        for chat_id, kind in jobs:
            footer = (
                "\n\n(Band karne ke liye /mutepromo)"
                if kind == "user"
                else "\n\n(Group admin /mutepromo se band kar sakta hai)"
            )
            for _attempt in range(2):
                try:
                    await bot.send_message(chat_id, text + footer, reply_markup=markup)
                    ok[kind] += 1
                except RetryAfter as e:
                    await asyncio.sleep(e.retry_after + 1)
                    continue  # ek baar dobara try
                except ChatMigrated as e:
                    db.execute("UPDATE groups SET chat_id=? WHERE chat_id=?", (e.new_chat_id, chat_id))
                    db.commit()
                    bad[kind] += 1
                except Forbidden:  # user ne bot block kiya ya bot group se nikal diya gaya
                    if kind == "user":
                        db.execute("UPDATE users SET promo_ok=0 WHERE user_id=?", (chat_id,))
                    else:
                        db.execute("DELETE FROM groups WHERE chat_id=?", (chat_id,))
                    db.commit()
                    bad[kind] += 1
                except Exception:
                    bad[kind] += 1
                break
            else:
                bad[kind] += 1
            await asyncio.sleep(0.06)  # Telegram ki rate limit se bachne ke liye
    finally:
        await bot.send_message(
            owner_chat,
            "✅ Promotion khatam.\n"
            f"👤 Users: {ok['user']} ko gayi, {bad['user']} ko nahi\n"
            f"👥 Groups: {ok['group']} mein gayi, {bad['group']} mein nahi",
        )


async def on_promo_button(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    q = update.callback_query
    if not (OWNER_ID and q.from_user.id == OWNER_ID):
        await q.answer("Sirf owner", show_alert=True)
        return
    if q.data == "promo:cancel":
        ctx.bot_data.pop("promo_pending", None)
        await q.answer("Cancel")
        try:
            await q.edit_message_text("❌ Promotion cancel ho gayi.")
        except Exception:
            pass
        return
    pending = ctx.bot_data.pop("promo_pending", None)
    if not pending:
        await q.answer("Ye request purani hai. /promo dobara likho.", show_alert=True)
        return
    await q.answer("Bhej raha hoon...")
    try:
        await q.edit_message_text("⏳ Promotion bhej raha hoon. Khatam hone par bata dunga.")
    except Exception:
        pass
    asyncio.create_task(run_broadcast(ctx.bot, q.message.chat_id, pending))


@owner_only
async def groups_cmd(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    rows = db.execute("SELECT chat_id, title, promo_ok FROM groups ORDER BY title LIMIT 40").fetchall()
    total = db.execute("SELECT COUNT(*) FROM groups").fetchone()[0]
    if not rows:
        await update.message.reply_text("Abhi kisi group mein bot nahi mila. Group mein bot add karo.")
        return
    lines = [f"{'🔔' if p else '🔕'} {t or c}" for c, t, p in rows]
    more = f"\n... aur {total - 40}" if total > 40 else ""
    await update.message.reply_text(f"👥 Groups ({total}):\n\n" + "\n".join(lines) + more + "\n\n🔕 = promo band")


@owner_only
async def setchannel(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    link = normalize_tg_link(arg_text(update))
    if not link:
        await update.message.reply_text("Aise likho: /setchannel @channelname\nya /setchannel https://t.me/channelname")
        return
    put_setting("channel_link", link)
    await update.message.reply_text(f"Official channel set ho gaya ✅\n{link}")


@owner_only
async def setgc(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    link = normalize_tg_link(arg_text(update))
    if not link:
        await update.message.reply_text("Aise likho: /setgc https://t.me/groupname")
        return
    put_setting("gc_link", link)
    await update.message.reply_text(f"Group link set ho gaya ✅\n{link}")


@owner_only
async def setowner(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    name = arg_text(update).lstrip("@")
    if not re.fullmatch(r"[A-Za-z0-9_]{5,32}", name):
        await update.message.reply_text("Aise likho: /setowner @username")
        return
    put_setting("owner_username", name)
    await update.message.reply_text(f"Owner button ab @{name} par jayega ✅")


@owner_only
async def settings_cmd(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    await update.message.reply_text(
        "⚙️ Bot settings\n\n"
        f"👤 Owner: @{get_setting('owner_username')}\n"
        f"📢 Channel: {get_setting('channel_link')}\n"
        f"👥 Group: {get_setting('gc_link')}\n"
        f"🎙 VC: {'ON' if VC_ENABLED else 'OFF'} ({len(vc_state)} group mein chal raha)\n"
        + (f"⚠️ VC error: {VC_ERROR}\n" if VC_ERROR else "")
        + "\n"
        "Controls:\n"
        "/promo <message> - users + groups ko promotion (pehle preview)\n"
        "/promo users|groups <message> - sirf DM ya sirf groups\n"
        "/groups - jin groups mein bot hai\n"
        "/setchannel <link> - official channel\n"
        "/setowner <@username> - owner button\n"
        "/setgc <link> - group link\n"
        "/stats - bot ke numbers"
    )


@owner_only
async def stats(update: Update, ctx: ContextTypes.DEFAULT_TYPE):
    users = db.execute("SELECT COUNT(*) FROM users").fetchone()[0]
    promo_on = db.execute("SELECT COUNT(*) FROM users WHERE promo_ok=1").fetchone()[0]
    searches = db.execute("SELECT COUNT(*) FROM searches").fetchone()[0]
    saved = db.execute("SELECT COUNT(*) FROM playlist").fetchone()[0]
    groups = db.execute("SELECT COUNT(*) FROM groups").fetchone()[0]
    await update.message.reply_text(
        f"📊 Stats\n\nUsers (DM): {users}\nPromo ON (users): {promo_on}\nGroups: {groups}\n"
        f"Searches: {searches}\nPlaylist gaane: {saved}"
    )


# ---------- startup ----------
PUBLIC_COMMANDS = [
    BotCommand("start", "Bot shuru karo"),
    BotCommand("help", "Commands aur help"),
    BotCommand("play", "Group VC mein gaana chalao"),
    BotCommand("pause", "VC: pause"),
    BotCommand("resume", "VC: resume"),
    BotCommand("skip", "VC: agla gaana"),
    BotCommand("stop", "VC: band karo"),
    BotCommand("queue", "VC: queue dekho"),
    BotCommand("playlist", "Meri playlist"),
    BotCommand("autoplay", "Meri searches ke hisab se gaana"),
]
OWNER_COMMANDS = PUBLIC_COMMANDS + [
    BotCommand("settings", "Owner: settings dekho"),
    BotCommand("promo", "Owner: promotion bhejo (preview ke baad)"),
    BotCommand("groups", "Owner: jin groups mein bot hai"),
    BotCommand("setchannel", "Owner: official channel set karo"),
    BotCommand("setowner", "Owner: owner username set karo"),
    BotCommand("setgc", "Owner: group link set karo"),
    BotCommand("stats", "Owner: bot stats"),
]


async def set_menu(app: Application):
    try:
        await app.bot.set_my_commands(PUBLIC_COMMANDS)  # sab ke liye
        if OWNER_ID:  # owner ke chat mein extra commands, baaki ko nahi dikhte
            await app.bot.set_my_commands(OWNER_COMMANDS, scope=BotCommandScopeChat(OWNER_ID))
    except Exception:
        pass  # owner ne abhi /start nahi kiya hoga; /start karke bot dobara chalao


def build_app():
    app = Application.builder().token(BOT_TOKEN).build()
    app.add_handler(CommandHandler("start", start))
    app.add_handler(CommandHandler("help", help_cmd))
    app.add_handler(CommandHandler("playlist", playlist))
    app.add_handler(CommandHandler("autoplay", autoplay_cmd))
    app.add_handler(CommandHandler("clearplaylist", clear_playlist))
    app.add_handler(CommandHandler("clearhistory", clear_history))
    app.add_handler(CommandHandler("mutepromo", mute_promo))
    app.add_handler(CommandHandler("unmutepromo", unmute_promo))
    # VC
    app.add_handler(CommandHandler("play", play_cmd))
    app.add_handler(CommandHandler(["pause", "resume", "skip", "stop", "queue"], vc_control_cmd))
    # owner
    app.add_handler(CommandHandler("promo", promo))
    app.add_handler(CommandHandler("groups", groups_cmd))
    app.add_handler(CommandHandler("setchannel", setchannel))
    app.add_handler(CommandHandler("setowner", setowner))
    app.add_handler(CommandHandler("setgc", setgc))
    app.add_handler(CommandHandler("settings", settings_cmd))
    app.add_handler(CommandHandler("stats", stats))
    # buttons (vc wala pehle)
    app.add_handler(CallbackQueryHandler(on_vc_button, pattern=r"^vc:"))
    app.add_handler(CallbackQueryHandler(on_help_button, pattern=r"^help:"))
    app.add_handler(CallbackQueryHandler(on_promo_button, pattern=r"^promo:"))
    app.add_handler(ChatMemberHandler(on_my_chat_member, ChatMemberHandler.MY_CHAT_MEMBER))
    app.add_handler(CallbackQueryHandler(on_button))
    app.add_handler(MessageHandler(filters.TEXT & ~filters.COMMAND & filters.ChatType.PRIVATE, on_text))
    return app


async def run():
    global assistant, calls, MediaStream, VC_ENABLED, VC_ERROR, assistant_id
    app = build_app()

    if VC_ENABLED:
        try:
            from pytgcalls import PyTgCalls
            from pytgcalls.types import MediaStream as _MediaStream
            from telethon import TelegramClient
            from telethon.sessions import StringSession

            MediaStream = _MediaStream
            assistant = TelegramClient(StringSession(SESSION_STRING), API_ID, API_HASH)
            calls = PyTgCalls(assistant)
        except Exception as e:
            traceback.print_exc()
            print("VC libraries load nahi hui (requirements.txt check karo):", e)
            VC_ERROR = f"Libraries load nahi hui - {type(e).__name__}: {str(e)[:250]}"
            VC_ENABLED = False

    async with app:
        await app.start()
        await app.updater.start_polling(allowed_updates=["message", "callback_query", "my_chat_member"])
        await set_menu(app)
        if VC_ENABLED:
            try:
                await assistant.start()
                assistant_id = (await assistant.get_me()).id
                try:
                    await assistant.get_dialogs()  # assistant ko apne groups ki entity cache karwao
                except Exception:
                    traceback.print_exc()
                await calls.start()
                print("VC ON: assistant account connect ho gaya.", flush=True)
            except Exception as e:
                traceback.print_exc()
                print("VC start nahi hua (SESSION_STRING/API_ID check karo):", e)
                VC_ERROR = f"VC start nahi hua - {type(e).__name__}: {str(e)[:250]}"
                VC_ENABLED = False
        if VC_ERROR and OWNER_ID:
            hint = (
                "requirements.txt mein 3 lines honi chahiye: python-telegram-bot, telethon, py-tgcalls>=2.0"
                if "Libraries" in VC_ERROR
                else "SESSION_STRING/API_ID/API_HASH check karo (assistant account ke saath wahi API ID/Hash use hua ho)"
            )
            try:
                await app.bot.send_message(OWNER_ID, f"⚠️ {VC_ERROR}\n\nHint: {hint}")
            except Exception:
                pass  # owner ne abhi /start nahi kiya hoga
        print("Bot chal raha hai. Band karne ke liye Ctrl+C.", flush=True)
        try:
            await asyncio.Event().wait()
        finally:
            await app.updater.stop()
            await app.stop()


if __name__ == "__main__":
    try:
        asyncio.run(run())
    except KeyboardInterrupt:
        pass
