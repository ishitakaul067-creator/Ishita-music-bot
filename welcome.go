package main

import (
 "context"
 "fmt"
 "net/url"
 "strings"
 "time"

 "github.com/ishitakaul07-exe/Ishita-music/internal/store"
 "github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

type welcomeDraft struct {
 UserID int64
 Text string
 PhotoFileID string
 VideoFileID string
 Buttons telegram.InlineKeyboard
 Mode string
}

func welcomeMenu() telegram.InlineKeyboard {
 return telegram.InlineKeyboard{
  {{Text:"📝 Text",CallbackData:"welcome:text"},{Text:"👀 Preview",CallbackData:"welcome:preview"}},
  {{Text:"🖼 Photo / Video",CallbackData:"welcome:media"},{Text:"🔗 Buttons",CallbackData:"welcome:buttons"}},
  {{Text:"💾 Save",CallbackData:"welcome:save",Style:telegram.StyleSuccess}},
 }
}
func (a *App) cmdSetWelcome(m *telegram.Message) {
 if m==nil || m.From==nil || (m.Chat.Type!="group" && m.Chat.Type!="supergroup") { if m!=nil { _,_=a.tg.SendMessage(m.Chat.ID,"⚠️ Use /setwelcome inside your group.",nil) }; return }
 ok,err:=a.tg.IsAdmin(m.Chat.ID,m.From.ID)
 if err!=nil || !ok { _,_=a.tg.SendMessage(m.Chat.ID,"🔒 Only group admins can configure welcome.",nil); return }
 a.welcomeMu.Lock()
 if a.welcomeDrafts==nil { a.welcomeDrafts=map[int64]*welcomeDraft{} }
 d:=a.welcomeDrafts[m.Chat.ID]
 if d==nil || d.UserID!=m.From.ID { d=&welcomeDraft{UserID:m.From.ID}; a.welcomeDrafts[m.Chat.ID]=d }
 a.welcomeMu.Unlock()
 _,_=a.tg.SendMessage(m.Chat.ID,"<b>💜 WELCOME MESSAGE SETUP</b>\n\n📝 Set text\n🖼 Add a photo\n🔗 Add link buttons\n👀 Preview your draft\n💾 Save for new members\n\nPlaceholders: <code>{name}</code> and <code>{id}</code>",welcomeMenu())
}
func (a *App) handleWelcomeCallback(cq *telegram.CallbackQuery) {
 if cq==nil || cq.Message==nil || cq.From==nil { return }
 chatID:=cq.Message.Chat.ID
 ok,err:=a.tg.IsAdmin(chatID,cq.From.ID)
 if err!=nil || !ok { _=a.tg.AnswerCallbackQuery(cq.ID,"Group admins only."); return }
 action:=strings.TrimPrefix(cq.Data,"welcome:")
 a.welcomeMu.Lock()
 d:=a.welcomeDrafts[chatID]
 if d==nil || d.UserID!=cq.From.ID { a.welcomeMu.Unlock(); _=a.tg.AnswerCallbackQuery(cq.ID,"Open /setwelcome first."); return }
 switch action {
 case "text","media","buttons":
  d.Mode=action
  a.welcomeMu.Unlock()
  prompt:=map[string]string{"text":"📝 Send the welcome text now. Use {name} and {id} placeholders.","media":"🖼 Send a photo OR video in this group. Its caption will be used as welcome text.","buttons":"🔗 Send one link per line: <code>Button name | https://example.com</code>"}[action]
  _=a.tg.AnswerCallbackQuery(cq.ID,"")
  _,_=a.tg.SendMessage(chatID,prompt,nil)
 case "preview":
  copyD:=*d
  a.welcomeMu.Unlock()
  _=a.tg.AnswerCallbackQuery(cq.ID,"Preview")
  a.sendWelcomeConfig(chatID,store.GroupWelcome{Text:copyD.Text,PhotoFileID:copyD.PhotoFileID,VideoFileID:copyD.VideoFileID,Buttons:copyD.Buttons})
 case "save":
  copyD:=*d
  a.welcomeMu.Unlock()
  if strings.TrimSpace(copyD.Text)=="" && copyD.PhotoFileID=="" && copyD.VideoFileID=="" { _=a.tg.AnswerCallbackQuery(cq.ID,"Add text or photo first."); return }
  if a.db==nil { _=a.tg.AnswerCallbackQuery(cq.ID,"Database unavailable."); return }
  ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
  err:=a.db.SaveGroupWelcome(ctx,store.GroupWelcome{ChatID:chatID,Text:copyD.Text,PhotoFileID:copyD.PhotoFileID,VideoFileID:copyD.VideoFileID,Buttons:copyD.Buttons})
  cancel()
  if err!=nil { _=a.tg.AnswerCallbackQuery(cq.ID,"Save failed."); return }
  a.welcomeMu.Lock(); delete(a.welcomeDrafts,chatID); a.welcomeMu.Unlock()
  _=a.tg.AnswerCallbackQuery(cq.ID,"Saved!")
  _,_=a.tg.SendMessage(chatID,"✅ <b>Welcome message saved!</b>",nil)
 default:
  a.welcomeMu.Unlock()
  _=a.tg.AnswerCallbackQuery(cq.ID,"Unknown option.")
 }
}
func (a *App) handleWelcomeInput(m *telegram.Message) bool {
 if m==nil || m.From==nil || (m.Chat.Type!="group" && m.Chat.Type!="supergroup") { return false }
 a.welcomeMu.Lock()
 d:=a.welcomeDrafts[m.Chat.ID]
 if d==nil || d.UserID!=m.From.ID || d.Mode=="" { a.welcomeMu.Unlock(); return false }
 mode:=d.Mode
 switch mode {
 case "text":
  if strings.TrimSpace(m.Text)=="" { a.welcomeMu.Unlock(); _,_=a.tg.SendMessage(m.Chat.ID,"Please send text.",nil); return true }
  d.Text=htmlEscape(m.Text)
 case "media":
  if len(m.Photo)>0 {
   d.PhotoFileID=m.Photo[len(m.Photo)-1].FileID
   d.VideoFileID=""
  } else if m.Video!=nil {
   d.VideoFileID=m.Video.FileID
   d.PhotoFileID=""
  } else {
   // End media capture immediately so later group messages are never
   // repeatedly treated as missing photo/video uploads.
   d.Mode=""
   a.welcomeMu.Unlock()
   _,_=a.tg.SendMessage(m.Chat.ID,"ℹ️ Media upload cancelled. Normal messages will not trigger this prompt. Tap 🖼 Photo / Video only when you want to add or replace welcome media.",nil)
   return true
  }
  if m.Caption!="" { d.Text=htmlEscape(m.Caption) }
 case "buttons":
  rows:=strings.Split(m.Text,"\n")
  buttons:=make(telegram.InlineKeyboard,0,len(rows))
  for _,line:=range rows {
   p:=strings.SplitN(strings.TrimSpace(line),"|",2); if len(p)!=2 { continue }
   label,link:=strings.TrimSpace(p[0]),strings.TrimSpace(p[1])
   u,e:=url.ParseRequestURI(link)
   if label=="" || e!=nil || u==nil || (u.Scheme!="https" && u.Scheme!="http") || u.Host=="" { continue }
   buttons=append(buttons,[]telegram.InlineButton{{Text:label,URL:link}})
   if len(buttons)==6 { break }
  }
  if len(buttons)==0 { a.welcomeMu.Unlock(); _,_=a.tg.SendMessage(m.Chat.ID,"Use <code>Name | https://example.com</code>.",nil); return true }
  d.Buttons=buttons
 }
 d.Mode=""
 a.welcomeMu.Unlock()
 if mode=="media" {
  _,_=a.tg.SendMessage(m.Chat.ID,"✅ Welcome media added to your draft. I won't ask again unless you tap 🖼 Photo / Video to replace it.",welcomeMenu())
 } else {
  _,_=a.tg.SendMessage(m.Chat.ID,"✅ Updated. Open /setwelcome again to continue.",nil)
 }
 return true
}
func (a *App) sendWelcomeConfig(chatID int64,cfg store.GroupWelcome) {
 text:=strings.TrimSpace(cfg.Text); if text=="" { text="💜 Welcome, {name}!" }
 if cfg.VideoFileID!="" { if _,err:=a.tg.SendVideoFileWithKeyboard(chatID,cfg.VideoFileID,text,cfg.Buttons); err!=nil { a.log.Warn("welcome video send failed","chat_id",chatID,"err",err) }; return }
 if cfg.PhotoFileID!="" { if _,err:=a.tg.SendPhoto(chatID,cfg.PhotoFileID,text,cfg.Buttons); err!=nil { a.log.Warn("welcome photo send failed","chat_id",chatID,"err",err) }; return }
 if _,err:=a.tg.SendMessage(chatID,text,cfg.Buttons); err!=nil { a.log.Warn("welcome send failed","chat_id",chatID,"err",err) }
}
// expandWelcomePlaceholders replaces supported Telegram user and group placeholders.
// Values are HTML-escaped because welcome messages use HTML mode. Telegram's Bot API
// does not expose a user's DC ID, so {dc_id} is intentionally left unchanged.
func expandWelcomePlaceholders(template string, user telegram.User, chat telegram.Chat, memberCount int) string {
 first := strings.TrimSpace(user.FirstName)
 last := strings.TrimSpace(user.LastName)
 full := strings.TrimSpace(first + " " + last)
 if full == "" { full = "there" }
 username := ""
 if user.Username != "" { username = "@" + user.Username }
 mention := fmt.Sprintf("<a href=\"tg://user?id=%d\">%s</a>", user.ID, htmlEscape(full))
 chatName := strings.TrimSpace(chat.Title)
 if chatName == "" { chatName = strings.TrimSpace(chat.FirstName + " " + chat.LastName) }
 chatUsername, chatLink := "", ""
 if chat.Username != "" {
  chatUsername = "@" + chat.Username
  chatLink = "<a href=\"https://t.me/" + url.PathEscape(chat.Username) + "\">" + htmlEscape(chatName) + "</a>"
 }
 now := time.Now()
 values := []string{
  "{name}", htmlEscape(full),
  "{NAME}", htmlEscape(full),
  "{first}", htmlEscape(first),
  "{FIRST}", htmlEscape(first),
  "{last}", htmlEscape(last),
  "{LAST}", htmlEscape(last),
  "{username}", htmlEscape(username),
  "{USERNAME}", htmlEscape(username),
  "{mention}", mention,
  "{MENTION}", mention,
  "{id}", fmt.Sprint(user.ID),
  "{ID}", fmt.Sprint(user.ID),
  "{language}", htmlEscape(user.LanguageCode),
  "{LANGUAGE}", htmlEscape(user.LanguageCode),
  "{chatname}", htmlEscape(chatName),
  "{CHATNAME}", htmlEscape(chatName),
  "{title}", htmlEscape(chatName),
  "{TITLE}", htmlEscape(chatName),
  "{chat_id}", fmt.Sprint(chat.ID),
  "{CHAT_ID}", fmt.Sprint(chat.ID),
  "{chat_username}", htmlEscape(chatUsername),
  "{CHAT_USERNAME}", htmlEscape(chatUsername),
  "{chat_link}", chatLink,
  "{CHAT_LINK}", chatLink,
  "{members}", fmt.Sprint(memberCount),
  "{MEMBERS}", fmt.Sprint(memberCount),
  "{count}", fmt.Sprint(memberCount),
  "{COUNT}", fmt.Sprint(memberCount),
  "{date}", now.Format("02 January 2006"),
  "{DATE}", now.Format("02 January 2006"),
  "{time}", now.Format("03:04 PM"),
  "{TIME}", now.Format("03:04 PM"),
 }
 return strings.NewReplacer(values...).Replace(template)
}

func (a *App) handleWelcomeNewMembers(m *telegram.Message) {
 if m==nil || a.db==nil { return }
 ctx,cancel:=context.WithTimeout(context.Background(),4*time.Second); cfg,err:=a.db.GetGroupWelcome(ctx,m.Chat.ID); cancel()
 if err!=nil || cfg==nil { return }
 memberCount, _ := a.tg.GetChatMemberCount(m.Chat.ID)
 for _,u:=range m.NewChatMembers {
  if u.IsBot { continue }
  welcomeText:=strings.TrimSpace(cfg.Text)
  if welcomeText=="" { welcomeText="💜 Welcome, {name}!" }
  text:=expandWelcomePlaceholders(welcomeText,u,m.Chat,memberCount)
  a.sendWelcomeConfig(m.Chat.ID,store.GroupWelcome{Text:text,PhotoFileID:cfg.PhotoFileID,VideoFileID:cfg.VideoFileID,Buttons:cfg.Buttons})
 }
}
func (a *App) cmdRemoveWelcome(m *telegram.Message) {
 if m==nil || m.From==nil || (m.Chat.Type!="group" && m.Chat.Type!="supergroup") { return }
 ok,err:=a.tg.IsAdmin(m.Chat.ID,m.From.ID); if err!=nil || !ok { _,_=a.tg.SendMessage(m.Chat.ID,"🔒 Group admins only.",nil); return }
 if a.db==nil { _,_=a.tg.SendMessage(m.Chat.ID,"💾 Database unavailable.",nil); return }
 ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second); err=a.db.RemoveGroupWelcome(ctx,m.Chat.ID); cancel()
 if err!=nil { _,_=a.tg.SendMessage(m.Chat.ID,"❌ Couldn't remove welcome.",nil); return }
 a.welcomeMu.Lock(); delete(a.welcomeDrafts,m.Chat.ID); a.welcomeMu.Unlock()
 _,_=a.tg.SendMessage(m.Chat.ID,"🗑 <b>Group welcome removed.</b>",nil)
}
