# WA Gate — Tasarım

Tarih: 2026-12-22 · Durum: onaylandı (2026-12-22) · Çalışma adı: **WA Gate**

## Amaç ve neden

Kullanıcı, bazı işleri (projeleri) bazı müşterilerine bağlı yürütüyor. AI agent'ların bu
müşterilerle olan WhatsApp yazışmalarını anlık takip edebilmesini, medya okuyabilmesini ve
gerektiğinde cevap verebilmesini istiyor — ama **yalnızca kendi izin verdiği sohbetlerde**.
Hesabın geri kalanı agent'lara hiç görünmemeli, hiçbir veri dışarı akmamalı, her işlem kayıt
altında olmalı. Uygulama kullanıcının kendi Mac'inde çalışır; arada üçüncü parti sunucu yoktur.

## Hedefler

- Kişisel WhatsApp hesabını QR ile "bağlı cihaz" olarak bağlamak.
- **Proje** tanımlamak: ad + üye sohbetler (kişi numaraları ve/veya gruplar). Tanımlama basit olmalı.
- MCP üzerinden agent'ların bir projenin **monitörünü talep üzerine açması**; o andan itibaren gelen
  ve kullanıcının kendi gönderdiği mesajları anlık alması.
- Okuma kapsamı: metin, medya (görsel, video, ses, belge, sticker), tepkiler, alıntılar (reply),
  düzenleme/silme olayları, kullanıcının kendi (fromMe) mesajları.
- Yazma kapsamı: metin gönderme, alıntılayarak cevap, tepki bırakma, medya gönderme — yalnızca proje
  üyesi sohbetlere, zorunlu gönderim limitiyle.
- Her agent kimliğiyle tanınır; her işlem denetim kaydına (audit log) yazılır.
- Menü çubuğu simgesi bağlantı durumunu gösterir; tıklanınca açılan menüde son denetim kayıtları görünür.
- macOS hedefli, Developer ID ile imzalı + notarize.

## Hedef olmayanlar

- Windows/Linux.
- Çoklu WhatsApp hesabı (v1'de tek hesap).
- Resmi WhatsApp Business API.
- Proje dışı sohbetlerin arşivlenmesi veya aranması.

## Anti-hedefler (çalışsa bile başarısızlık sayılır)

- İzinsiz bir sohbetin mesajı, medyası veya adı herhangi bir agent'a ulaşırsa.
- İzinsiz bir numaraya/gruba mesaj, tepki veya medya gidebilirse.
- Bir agent başka bir agent'ın kimliğiyle işlem yapabilirse veya kaydı olmayan bir işlem olursa.
- Hesap, toplu/hızlı gönderim yüzünden WhatsApp tarafından banlanırsa.

## Kısıtlar

- WhatsApp protokolü resmi değil (whatsmeow). Ban riski kalıcıdır; limitler bunu azaltmak içindir.
- WhatsApp artık LID (gizli kimlik) adreslemesi kullanıyor: aynı kişi `905xx@s.whatsapp.net` veya
  `xxxx@lid` olarak gelebilir. İzin kontrolü telefon numarası ↔ LID eşlemesini (whatsmeow LID store)
  çözmeli; eşleme bilinmiyorsa mesaj **reddedilir** (fail-closed).
- Makinede Rust/cargo kurulu değil; Tauri için rustup kurulumu gerekecek (kullanıcı onayıyla).

## Yaklaşımlar

1. **Tauri (Rust kabuk) + Go sidecar (whatsmeow)** — *seçildi.* En olgun WhatsApp kütüphanesi; tepki,
   alıntı, medya, grup desteği sağlam. Bedeli: iki dil, iki binary imzalamak.
2. Saf Rust + whatsapp-rust — tek binary, ama kütüphane genç (v0.6); detaylarda eksik riski.
3. Electron + Baileys — tek dil (TS) ama ağır, kullanıcının istediği yığın değil.

## Mimari

```
┌──────────────── WA Gate.app ─────────────────────────────┐
│ Tauri (Rust)                                             │
│  • menü çubuğu simgesi + menü (durum, son kayıtlar)       │
│  • pencere: Vite + React + Astryx                         │
│  • sidecar'ı başlatır/izler, yeniden başlatır            │
│  • kontrol token'ını Keychain'de tutar                    │
│        │ 127.0.0.1 HTTP + SSE (kontrol API, token'lı)     │
│ Go sidecar "wagated"                                      │
│  • whatsmeow istemcisi (QR, bağlantı, olaylar, medya)    │
│  • İzin Kapısı (Gate): tek giriş/çıkış noktası           │
│  • SQLite (app.db) + whatsmeow store (wa.db)              │
│  • MCP sunucusu (Streamable HTTP, 127.0.0.1:PORT/mcp)    │
│  • limitler, denetim kaydı                               │
└──────────────────────────────────────────────────────────┘
        ▲ MCP (Bearer agent token)
   Claude Code / Claude Desktop / diğer agent'lar
```

Kural: **tüm iş mantığı Go'da.** Rust kabuk incedir; UI verisini Go kontrol API'sinden alır. Böylece
izin mantığı tek yerde, tek dilde test edilir.

### İzin Kapısı (en kritik parça)

- Gelen her whatsmeow olayı (Message, Receipt, HistorySync, reaction, edit, revoke) önce Gate'ten geçer.
  Sohbet JID'si (LID ise PN'ye çözülerek) herhangi bir projenin üyesi değilse olay **diske yazılmadan
  ve hiçbir yere iletilmeden atılır.**
- Giden her işlem (gönder, tepki, alıntı, medya) Gate'ten geçer: hedef sohbet, agent'ın o anda yetkili
  olduğu projenin üyesi değilse reddedilir ve red kaydı yazılır.
- Grup üyeliği: grup projeye eklendiyse gruptaki tüm mesajlar (herkesten) görünür; gruba gönderim serbest
  (limit dahilinde). Gruptaki bir kişiye özelden yazmak için o kişinin ayrıca eklenmesi gerekir.
- Proje üyeliği değişince etkisi anında olur; açık monitörler yeni listeye göre filtreler.

### Proje modeli

- Proje: `id, ad, renk, notlar, created_at, archived`.
- Üye: `proje_id, tür (kişi|grup), jid, görünen_ad`. Kişi numara ile eklenir (E.164), uygulama
  `IsOnWhatsApp` ile doğrular. Grup, bağlı hesabın gruplarından listeden seçilir.
- Bir sohbet birden çok projede olabilir.
- Geçmiş: bir sohbet projeye eklendiğinde **eklendiği andan itibaren** mesajlar saklanır. Eski geçmiş
  (history sync) yalnızca o an zaten izinli sohbetler için saklanır.

### Agent kimliği

- Kullanıcı UI'da "Agent ekle" der: ad (ör. "Claude Code – Proje X"), hangi projelere erişebileceği,
  okuma mı / okuma+yazma mı. Uygulama bir **agent token'ı** üretir (bir kez gösterilir, hash'i saklanır).
- MCP isteği `Authorization: Bearer <token>` ile gelir; kimlik token'dan belirlenir.
- Ayrıca her MCP oturumu ilk iş `hello` aracını çağırmak zorunda: agent kendini tanıtır (model/istemci,
  ne için bağlandığı). `hello` çağrılmadan diğer araçlar reddedilir. Tanıtım metni denetim kaydına yazılır.
- Token iptal edilebilir; iptal anında açık monitörler kapanır.

### MCP araçları

| Araç | Ne yapar |
|---|---|
| `hello(client, purpose)` | Oturum tanıtımı (zorunlu ilk çağrı) |
| `list_projects()` | Agent'ın yetkili olduğu projeler + üyeler |
| `open_monitor(project_id)` | Monitör açar, `monitor_id` döner |
| `wait_for_messages(monitor_id, timeout_s≤60)` | Yeni olay gelene kadar bekler (long-poll), olayları döner |
| `close_monitor(monitor_id)` | Monitörü kapatır |
| `get_history(project_id, chat, before?, limit)` | Saklanmış geçmiş (yalnız izinli) |
| `get_media(message_id)` | Medyayı indirir; görseli MCP image içeriği olarak, diğerlerini dosya yolu + meta ile döner |
| `send_message(chat, text, reply_to?)` | Metin / alıntılı cevap |
| `send_reaction(message_id, emoji)` | Tepki (boş emoji = kaldır) |
| `send_media(chat, file_path, caption?, reply_to?)` | Medya gönderir |
| `mark_read(message_id)` | Okundu bilgisi — yalnız açıkça çağrılınca |

Olay biçimi: `{id, chat, chat_name, sender, sender_name, from_me, timestamp, type, text, media?{kind,mime,size,caption}, quoted?{id,text,sender}, reaction?{target_id,emoji}, edited?, revoked?}`.
Monitörler süresiz açık kalmaz: 10 dk hiç `wait_for_messages` çağrılmazsa otomatik kapanır.

### Gönderim limitleri (zorunlu, kapatılamaz; değerler ayarlanabilir)

- Agent başına: 6 mesaj/dakika, 60 mesaj/saat.
- Sohbet başına: 20 mesaj/saat.
- Hesap geneli: 200 mesaj/gün.
- Her gönderim arasında rastgele 1–3 sn gecikme + "yazıyor…" göstergesi.
- Menü çubuğunda **"Tüm gönderimi durdur"** anahtarı (tek tık).
- Limit aşımı → araç hata döner, kayda yazılır.

### Denetim kaydı

- Her MCP çağrısı (kabul/red), her gönderim, monitör aç/kapa, proje/üye/agent değişikliği, bağlantı
  olayları. Alanlar: zaman, aktör (agent adı veya "kullanıcı"), işlem, hedef, sonuç, ayrıntı.
- Sadece ekleme yapılır (append-only); UI'dan silinemez. 90 gün saklama (ayarlanabilir).
- Menü çubuğu menüsü son ~15 kaydı gösterir; "Tümünü göster" pencereyi açar.

### Depolama (SQLite — dikkatli)

- İki ayrı dosya: `wa.db` (whatsmeow'un kendi oturum/anahtar deposu) ve `app.db` (projeler, mesajlar,
  agent'lar, kayıt). Biri bozulsa diğeri etkilenmez.
- Konum: `~/Library/Application Support/WA Gate/`, dizin izni 0700, dosyalar 0600.
- `journal_mode=WAL`, `foreign_keys=ON`, `busy_timeout=5000`, `synchronous=NORMAL`.
- Tek yazıcı: Go tarafında tek bir yazma bağlantısı + okuma havuzu; Rust kabuk DB'ye **hiç** dokunmaz.
- Sürümlü migration'lar (`schema_version`), başlangıçta otomatik; migration öncesi otomatik yedek
  (`VACUUM INTO`).
- Medya dosyaları DB'de değil, `media/` dizininde; agent token'ları yalnız hash olarak.
- Proje dışı sohbetlerden hiçbir mesaj içeriği yazılmaz.

### UI (Astryx)

- **Menü çubuğu:** simge rengi = durum (bağlı / bağlanıyor / kopuk / QR bekliyor). Menü: durum satırı,
  açık monitör sayısı, son kayıtlar, "Gönderimi durdur", "Pencereyi aç", "Çıkış".
- **Pencere sekmeleri:** Bağlantı (QR, durum, çıkış yap) · Projeler (liste, üye ekle: numara yaz veya
  gruptan seç) · Agent'lar (ekle, yetki, token, iptal, MCP yapılandırma parçacığını kopyala) · Kayıt
  (filtrelenebilir tablo) · Ayarlar (limitler, saklama süresi, açılışta başlat).
- Dock simgesi yok (LSUIElement); pencere kapatılınca uygulama arka planda çalışmaya devam eder.

### Paketleme

- Go sidecar Tauri `externalBin` olarak gömülür (arm64 + x86_64 universal).
- Developer ID Application ile imza, hardened runtime, notarize (`notarytool`). Sidecar da aynı kimlikle
  imzalanır.
- Açılışta başlatma: `tauri-plugin-autostart` (LaunchAgent).

## Builder'a bırakılanlar

- Go MCP kütüphanesi (resmi `modelcontextprotocol/go-sdk` tercih), HTTP yönlendirici, SQLite sürücüsü
  (whatsmeow ile uyumlu, CGO'suz tercih: `modernc.org/sqlite`).
- Kontrol API'sinin uç noktaları, port seçimi (sabit varsayılan + çakışmada değiştir).
- UI'nın sayfa içi düzeni, Astryx temasının seçimi.
- Test stratejisi; ancak İzin Kapısı için birim testleri zorunlu (izinli/izinsiz, LID/PN, grup, fromMe).

## İnceleme sonrası kararlar

- **Bilinmeyen LID (benim kararım):** Üye eklenirken numara usync ile LID'e çözülür ve eşleme saklanır.
  Yine de eşlemesi bilinmeyen bir LID'den mesaj gelirse mesaj diske yazılmaz, 10 dakika bellekte
  bekletilir ve whatsmeow'dan eşleme istenir. Eşleme izinli bir üyeye çıkarsa mesaj teslim edilir,
  çıkmazsa atılır. Hiçbir durumda diske ya da agent'a izinsiz veri gitmez.
- **`send_media` dosya erişimi (benim kararım):** Agent rastgele dosya yolu veremez. İki yol var:
  (a) içerik base64 olarak satır içinde gönderilir (≤16 MB), ya da (b) yol yalnızca
  `~/Library/Application Support/WA Gate/outbox/` altında olabilir. Symlink ve `..` çözümlenip kontrol edilir.
- **Astryx (cevaplandı):** Meta'nın açık kaynak React tasarım sistemi `facebook/astryx` (MIT, StyleX).
  Paketler `@astryxdesign/core` ve bir tema paketi. Proje beta olduğu için sürüm sabitlenir.
- **MCP istemcileri (benim kararım):** Ana yol Streamable HTTP (Claude Code için). Claude Desktop yalnızca
  stdio desteklediği için aynı Go binary'ye `wagated mcp-stdio --token …` alt komutu eklenir. Bu komut
  stdio'yu yerel HTTP'ye köprüler, böylece üçüncü bir binary gerekmez. `wait_for_messages` için timeout
  varsayılanı 25 sn, üst sınırı 55 sn.
- **Sohbet projeden çıkarılınca (benim kararım):** O sohbet artık hiçbir projede kalmadıysa mesajları ve
  medyası kalıcı olarak silinir. UI bunu önceden onaylatır. Proje arşivlenince içindeki veri kalır ama
  agent'lara görünmez. Mesaj ve medya saklama süresi varsayılan 30 gün (ayarlanabilir), denetim kaydı 90 gün.
- **Dağıtım (kullanıcı kararı):** Uygulama başkalarına da dağıtılacak. Bu yüzden şunlar eklenir:
  Tauri updater (ed25519 imza anahtarı, güncelleme manifesti), DMG paketleme, ilk açılış kurulum ekranı
  (bağlan → proje oluştur → agent ekle), resmi olmayan protokol ve ban riski için açık uyarı ve onay.
  Sürüm hattı: yerel bir `scripts/release.sh` betiği şu sırayla çalışır: build, universal binary, imza,
  notarize, staple, DMG ve manifest. CI sonraki aşamaya bırakıldı.
