package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
)

type fontAlphabet struct {
	name string
	upper string
	lower string
	digits string
}

var fontAlphabets = []fontAlphabet{
	{"Bold", "𝐀𝐁𝐂𝐃𝐄𝐅𝐆𝐇𝐈𝐉𝐊𝐋𝐌𝐍𝐎𝐏𝐐𝐑𝐒𝐓𝐔𝐕𝐖𝐗𝐘𝐙", "𝐚𝐛𝐜𝐝𝐞𝐟𝐠𝐡𝐢𝐣𝐤𝐥𝐦𝐧𝐨𝐩𝐪𝐫𝐬𝐭𝐮𝐯𝐰𝐱𝐲𝐳", "𝟎𝟏𝟐𝟑𝟒𝟓𝟔𝟕𝟖𝟗"},
	{"Italic", "𝐴𝐵𝐶𝐷𝐸𝐹𝐺𝐻𝐼𝐽𝐾𝐿𝑀𝑁𝑂𝑃𝑄𝑅𝑆𝑇𝑈𝑉𝑊𝑋𝑌𝑍", "𝑎𝑏𝑐𝑑𝑒𝑓𝑔ℎ𝑖𝑗𝑘𝑙𝑚𝑛𝑜𝑝𝑞𝑟𝑠𝑡𝑢𝑣𝑤𝑥𝑦𝑧", ""},
	{"Bold Italic", "𝑨𝑩𝑪𝑫𝑬𝑭𝑮𝑯𝑰𝑱𝑲𝑳𝑴𝑵𝑶𝑷𝑸𝑹𝑺𝑻𝑼𝑽𝑾𝑿𝒀𝒁", "𝒂𝒃𝒄𝒅𝒆𝒇𝒈𝒉𝒊𝒋𝒌𝒍𝒎𝒏𝒐𝒑𝒒𝒓𝒔𝒕𝒖𝒗𝒘𝒙𝒚𝒛", ""},
	{"Script", "𝒜ℬ𝒞𝒟ℰℱ𝒢ℋℐ𝒥𝒦ℒℳ𝒩𝒪𝒫𝒬ℛ𝒮𝒯𝒰𝒱𝒲𝒳𝒴𝒵", "𝒶𝒷𝒸𝒹ℯ𝒻ℊ𝒽𝒾𝒿𝓀𝓁𝓂𝓃ℴ𝓅𝓆𝓇𝓈𝓉𝓊𝓋𝓌𝓍𝓎𝓏", ""},
	{"Bold Script", "𝓐𝓑𝓒𝓓𝓔𝓕𝓖𝓗𝓘𝓙𝓚𝓛𝓜𝓝𝓞𝓟𝓠𝓡𝓢𝓣𝓤𝓥𝓦𝓧𝓨𝓩", "𝓪𝓫𝓬𝓭𝓮𝓯𝓰𝓱𝓲𝓳𝓴𝓵𝓶𝓷𝓸𝓹𝓺𝓻𝓼𝓽𝓾𝓿𝔀𝔁𝔂𝔃", ""},
	{"Fraktur", "𝔄𝔅ℭ𝔇𝔈𝔉𝔊ℌℑ𝔍𝔎𝔏𝔐𝔑𝔒𝔓𝔔ℜ𝔖𝔗𝔘𝔙𝔚𝔛𝔜ℨ", "𝔞𝔟𝔠𝔡𝔢𝔣𝔤𝔥𝔦𝔧𝔨𝔩𝔪𝔫𝔬𝔭𝔮𝔯𝔰𝔱𝔲𝔳𝔴𝔵𝔶𝔷", ""},
	{"Bold Fraktur", "𝕬𝕭𝕮𝕯𝕰𝕱𝕲𝕳𝕴𝕵𝕶𝕷𝕸𝕹𝕺𝕻𝕼𝕽𝕾𝕿𝖀𝖁𝖂𝖃𝖄𝖅", "𝖆𝖇𝖈𝖉𝖊𝖋𝖌𝖍𝖎𝖏𝖐𝖑𝖒𝖓𝖔𝖕𝖖𝖗𝖘𝖙𝖚𝖛𝖜𝖝𝖞𝖟", ""},
	{"Double Struck", "𝔸𝔹ℂ𝔻𝔼𝔽𝔾ℍ𝕀𝕁𝕂𝕃𝕄ℕ𝕆ℙℚℝ𝕊𝕋𝕌𝕍𝕎𝕏𝕐ℤ", "𝕒𝕓𝕔𝕕𝕖𝕗𝕘𝕙𝕚𝕛𝕜𝕝𝕞𝕟𝕠𝕡𝕢𝕣𝕤𝕥𝕦𝕧𝕨𝕩𝕪𝕫", ""},
	{"Monospace", "𝙰𝙱𝙲𝙳𝙴𝙵𝙶𝙷𝙸𝙹𝙺𝙻𝙼𝙽𝙾𝙿𝚀𝚁𝚂𝚃𝚄𝚅𝚆𝚇𝚈𝚉", "𝚊𝚋𝚌𝚍𝚎𝚏𝚐𝚑𝚒𝚓𝚔𝚕𝚖𝚗𝚘𝚙𝚚𝚛𝚜𝚝𝚞𝚟𝚠𝚡𝚢𝚣", "𝟶𝟷𝟸𝟹𝟺𝟻𝟼𝟽𝟾𝟿"},
	{"Sans Serif", "𝖠𝖡𝖢𝖣𝖤𝖥𝖦𝖧𝖨𝖩𝖪𝖫𝖬𝖭𝖮𝖯𝖰𝖱𝖲𝖳𝖴𝖵𝖶𝖷𝖸𝖹", "𝖺𝖻𝖼𝖽𝖾𝖿𝗀𝗁𝗂𝗃𝗄𝗅𝗆𝗇𝗈𝗉𝗊𝗋𝗌𝗍𝗎𝗏𝗐𝗑𝗒𝗓", ""},
	{"Sans Bold", "𝗔𝗕𝗖𝗗𝗘𝗙𝗚𝗛𝗜𝗝𝗞𝗟𝗠𝗡𝗢𝗣𝗤𝗥𝗦𝗧𝗨𝗩𝗪𝗫𝗬𝗭", "𝗮𝗯𝗰𝗱𝗲𝗳𝗴𝗵𝗶𝗷𝗸𝗹𝗺𝗻𝗼𝗽𝗾𝗿𝘀𝘁𝘂𝘃𝘄𝘅𝘆𝘇", "𝟬𝟭𝟮𝟯𝟰𝟱𝟲𝟳𝟴𝟵"},
	{"Sans Bold Italic", "𝘼𝘽𝘾𝘿𝙀𝙁𝙂𝙃𝙄𝙅𝙆𝙇𝙈𝙉𝙊𝙋𝙌𝙍𝙎𝙏𝙐𝙑𝙒𝙓𝙔𝙕", "𝙖𝙗𝙘𝙙𝙚𝙛𝙜𝙝𝙞𝙟𝙠𝙡𝙢𝙣𝙤𝙥𝙦𝙧𝙨𝙩𝙪𝙫𝙬𝙭𝙮𝙯", ""},
	{"Circled", "ⒶⒷⒸⒹⒺⒻⒼⒽⒾⒿⓀⓁⓂⓃⓄⓅⓆⓇⓈⓉⓊⓋⓌⓍⓎⓏ", "ⓐⓑⓒⓓⓔⓕⓖⓗⓘⓙⓚⓛⓜⓝⓞⓟⓠⓡⓢⓣⓤⓥⓦⓧⓨⓩ", "⓪①②③④⑤⑥⑦⑧⑨"},
	{"Fullwidth", "ＡＢＣＤＥＦＧＨＩＪＫＬＭＮＯＰＱＲＳＴＵＶＷＸＹＺ", "ａｂｃｄｅｆｇｈｉｊｋｌｍｎｏｐｑｒｓｔｕｖｗｘｙｚ", "０１２３４５６７８９"},
	{"Small Caps", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "ᴀʙᴄᴅᴇғɢʜɪᴊᴋʟᴍɴᴏᴘǫʀsᴛᴜᴠᴡxʏᴢ", ""},
	{"Underline", "", "", ""},
	{"Strikethrough", "", "", ""},
	{"Overline", "", "", ""},
	{"Wide Spaced", "", "", ""},
	{"Admin Notification", "ᴀʙᴄᴅᴇғɢʜɪᴊᴋʟᴍɴᴏᴘǫʀsᴛᴜᴠᴡxʏᴢ", "ᴀʙᴄᴅᴇғɢʜɪᴊᴋʟᴍɴᴏᴘǫʀsᴛᴜᴠᴡxʏᴢ", ""},
}

func transformFont(input string, font fontAlphabet) string {
	upper, lower, digits := []rune(font.upper), []rune(font.lower), []rune(font.digits)
	var b strings.Builder
	for _, r := range input {
		switch {
		case r >= 'A' && r <= 'Z' && len(upper) == 26:
			b.WriteRune(upper[r-'A'])
		case r >= 'a' && r <= 'z' && len(lower) == 26:
			b.WriteRune(lower[r-'a'])
		case r >= '0' && r <= '9' && len(digits) == 10:
			b.WriteRune(digits[r-'0'])
		case font.name == "Underline" && r != ' ':
			b.WriteRune(r)
			b.WriteRune('\u0332')
		case font.name == "Strikethrough" && r != ' ':
			b.WriteRune(r)
			b.WriteRune('\u0336')
		case font.name == "Overline" && r != ' ':
			b.WriteRune(r)
			b.WriteRune('\u0305')
		case font.name == "Wide Spaced" && r != ' ':
			if b.Len() > 0 {
				b.WriteRune(' ')
			}
			b.WriteRune(r)
		case font.name == "Fullwidth" && r >= 33 && r <= 126:
			b.WriteRune(r + 0xFEE0)
		case font.name == "Fullwidth" && r == ' ':
			b.WriteRune('　')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (a *App) cmdFont(m *telegram.Message, args string) {
	if m == nil {
		return
	}
	if m.ReplyToMessage == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "↩️ Reply to a text message, then use /font 1 to /font 20. Without a reply, nothing will be changed.", nil)
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(args))
	if err != nil || n < 1 || n > len(fontAlphabets) {
		_, _ = a.tg.SendMessage(m.Chat.ID, "✦ Choose a font number from 1 to 20:\n"+fontList(), nil)
		return
	}
	source := strings.TrimSpace(m.ReplyToMessage.Text)
	if source == "" {
		source = strings.TrimSpace(m.ReplyToMessage.Caption)
	}
	if source == "" {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ The replied message has no text or caption to style.", nil)
		return
	}
	result := transformFont(source, fontAlphabets[n-1])
	_, _ = a.tg.SendReplyMessagePlain(m.Chat.ID, m.ReplyToMessage.MessageID, result)
}

func fontList() string {
	var b strings.Builder
	for i, f := range fontAlphabets {
		fmt.Fprintf(&b, "%d. %s — %s\n", i+1, f.name, transformFont("Ishita Music 123", f))
	}
	return strings.TrimSpace(b.String())
}

func (a *App) cmdFonts(m *telegram.Message) {
	if m == nil {
		return
	}
	var b strings.Builder
	b.WriteString("✦ 20 FONT STYLES\n")
	b.WriteString("Reply to any text and use /font 1 to /font 20.\n\n")
	for i, f := range fontAlphabets {
		fmt.Fprintf(&b, "%02d · %s\n%s\n\n",
			i+1, f.name, htmlEscape(transformFont("Ishita Music 123", f)))
	}
	_, _ = a.tg.SendMessagePlain(m.Chat.ID, b.String())
}
