# Değişiklik günlüğü

`CHANGELOG.md` dosyasının Türkçesi. Sürümler, başlıklar ve maddeler o dosyadaki sırayla yazılır.
Maddesi eksik kalan bir sürüm Türkçe sayfada İngilizce notlarıyla görünür; `pnpm check` bunu söyler.

## [0.0.3] - 2026-12-25

### Öne çıkanlar

- Pigeonhole saatlerce açık kaldıktan sonra pencere ve menü çubuğu paneli artık yanıt vermeyi kesmez.
- WhatsApp, ağ değişince saniyeler içinde yeniden bağlanır; ağ yokken açılırsa ağ gelince kendisi bağlanır.
- Claude Desktop ve stdio köprüsünü kullanan diğer istemciler, Pigeonhole yeniden başlayınca bağlı kalır.
- Onayınızı bekleyen agent’a bu durum, karşılaştırılacak kodla birlikte bildirilir.
- Yeni köprüyü kullanması için bu güncellemeden sonra Claude Desktop’ı bir kez yeniden başlatın.
- 0.0.1’den geçiyorsanız sonrasında geri dönemezsiniz; Windows’ta aşağıdaki kurulum dosyası gerekir.

### Değişenler

- stdio köprüsüyle kurulan bir bağlantı onay beklerken agent’a bu durum, karşılaştırılacak kodla birlikte
  bildirilir ve onaydan sonra kaldığı yerden devam eder. Eskiden istemci vazgeçene kadar yanıt alamazdı.
- stdio köprüsünden gelen isteklerin kodu uygulamada da görünür.

### Düzeltilenler

- stdio köprüsü (Claude Desktop), Pigeonhole yeniden başlayınca ya da oturum bir saat boşta kalınca
  kendiliğinden yeniden bağlanır. Eskiden istemci yeniden başlatılana kadar dururdu. Yarıda kalan bir
  çağrı bildirilir ve tekrarlanmaz.
- İstemcinin iptal ettiği bir çağrı artık başarısız araç olarak günlüğe yazılmaz.
- Ağ değişince WhatsApp saniyeler içinde yeniden bağlanır. Eskiden kopan bağlantıyı ancak yaklaşık
  3 dakika sonra fark ediyor, çevrimdışıyken denemeler arasında gittikçe daha uzun bekliyordu.
- Ağ yokken başlatılan Pigeonhole, ağ gelince kendiliğinden bağlanır.
- Saatlerce çalıştıktan sonra pencere yükleme ekranında kalabiliyor, menü çubuğu paneli de yeniden
  başlatılana kadar güncellenmeyebiliyordu. Örneğin pencere arka plandayken sessiz kalan bir olay akışı
  bağlantısını açık tutuyor, birkaç tanesi arayüzün açabileceği bütün bağlantıları dolduruyordu.

## [0.0.2] - 2026-12-23

### Öne çıkanlar

- Kişileri WhatsApp kullanıcı adıyla ekleyin, numaralarını gizleseler bile.
- Agent’lar monitörü tekrar ya da boşluk olmadan sürdürür veya projeyi `pigeonholed watch` ile izler.
- macOS: menü çubuğu paneli açılıp da çizilmezse yeniden gösterilir, *Oturum açılışında başlat* kaydı
  Pigeonhole adıyla görünür.
- Sonraki bir sürüm güncellemeyi zorunlu kılabilir; daha yeni verilerle açılan eski sürüm de bunu söyler.
- Bu güncelleme veritabanını değiştirir: sonrasında 0.0.1’e dönemezsiniz.
- Windows: 0.0.1 bu güncellemeyi kendisi kuramaz. Aşağıdaki kurulum dosyasını indirip çalıştırın.

### Eklenenler

- Kişiler WhatsApp kullanıcı adıyla da eklenebilir, telefon numaralarını gizleseler bile. Hesap
  kullanıcı adı anahtarı isterse uygulama onu da sorar.
- Zorunlu güncellemeler: bir sürüm, çalışmasına izin verilen en eski sürümü ve nedenini belirtebilir.
  Daha eski kurulumlar durur, agent’ların bağlantısını keser ve güncelleme kurulana kadar nedeni ve
  güncellemeyi gösterir.
- Güncellemeler sayfası ve kurulum penceresi, bir güncelleme veritabanını değiştiriyorsa yüklü sürüme
  geri dönülemeyeceğini söyler.
- Daha yeni bir sürümün verileriyle açılan eski sürüm bunu söyler ve güncellemeyi önerir. Eskiden
  “Pigeonhole başlatılıyor…” ekranında kalırdı.
- `get_history`, bir sohbette daha eski mesaj saklanmıyorsa bunu söyler (`no_older_stored`) ve daha
  fazlası gelebilecekse `fetch_history` aracına yönlendirir.
- `open_monitor` da bir `cursor` döndürür.
- `pigeonholed watch --project <id>` yeni olayları JSON satırları olarak yazar. Komut çalıştırabilen
  bir agent, `wait_for_messages` çağrısını yinelemek yerine mesaj gelince uyanır.

### Değişenler

- İlk güncelleme denetimi hemen açılışta yapılır, başarısız olan denetim 5 dakika sonra yinelenir.
- `fetch_history` ile gelen mesajlar monitörlere artık tek tek iletilmez. Monitörler `history_filled`
  alır; mesajları `get_history` ile okuyun.

### Düzeltilenler

- Kişi eklerken görünmez karakterlerle ya da alışılmadık boşluklarla yapıştırılan numaralar, `+` olsun
  olmasın kabul edilir. Eskiden doğru görünseler de reddediliyorlardı.
- Ülke kodu olmadan yazılan numara (`0555…` ya da `555…`) başka bir ülkenin numarası gibi aranmaz, bir
  ipucuyla reddedilir. 10 hane ve altındaki numaralarda `+` gerekir.
- Windows: uygulama içinden güncelleme kurmak, indirmeden sonra duruyordu.
- Monitörün `cursor` değeri hiç geri gitmez: eski bir mesaj düzenlendiğinde, sürdürülen monitör ondan
  sonraki mesajları ikinci kez iletmez.
- `cursor`, ilk olaydan önce bile boş olmaz.
- `fetch_history` ile gelen eski mesajlar yeni mesaj gibi yeniden iletilmez ve yeni mesajları
  yeniden iletimin dışına itmez.
- Geçmiş eşitlemeleri en eskiden başlayarak iletilir.
- Beklerken projesi elinden alınan agent’a bu her zaman söylenir; bazen monitörün süresinin dolduğu ve
  yeniden açması gerektiği söyleniyordu.
- macOS: *Oturum açılışında başlat* açıkken sistem bildirimi ile Giriş Öğeleri ve Uzantılar, geliştiricinin adı
  yerine simgesiyle Pigeonhole’ü gösterir. 0.0.1’in kaydı ilk açılışta değiştirilir.
- macOS: uygulama bir süre çalıştıktan sonra menü çubuğu simgesine tıklamak, hiç çizilmeyen bir panel
  açabiliyordu. Uygulama artık bunu fark eder, paneli yeniden gösterir ve nerede olduğunu günlüğe yazar.

## [0.0.1] - 2026-12-23

Herkese açık ilk sürüm.

### Öne çıkanlar

- Yapay zekâ agent’larını WhatsApp’ınıza bağlayın, her projede yalnızca izin verdiğiniz kişi ve
  grupları görsünler.
- Sesli ve görüntülü mesajlar kendi bilgisayarınızda yazıya dökülür.
- IBAN, kimlik ve kart numaraları için maskeleme, seçtiğiniz kelimeler için uyarı.
- Sessiz saatler, süreli agent erişimi ve günlük etkinlik raporu.
- Claude, Codex, Cursor ve OpenCode için tek tıkla bağlantı.
- macOS (Apple Silicon ve Intel) ile Windows 10 ve 11’de çalışır.

### Eklenenler

- macOS menü çubuğu uygulaması (Tauri 2) ve whatsmeow üzerine kurulu, Go ile yazılmış arka plan
  servisi (`pigeonholed`).
- Ana pencere açıkken uygulama Dock’ta ve Cmd-Tab geçişinde görünür; pencere kapanınca yalnızca menü
  çubuğunda kalır.
- Uygulama içi güncellemeler: açılışta ve 6 saatte bir denetim, kenar çubuğunda yüklü sürümü, yeni
  sürümü ve notlarını gösteren Güncellemeler sayfası, menü çubuğu panelinde bir satır. Güncelleme
  yalnızca siz onaylayınca kurulur; imzası denetlenir, uygulama yeni sürümle yeniden başlar.
- Kişisel WhatsApp hesabı QR kodla bağlı cihaz olarak eşleştirilir. Önce risk uyarısını kabul
  etmeniz gerekir.
- Projeler: izin verdiğiniz kişileri (telefon numarasıyla eklenir, WhatsApp’ta kontrol edilir) ve
  grupları (hesabınızdan seçilir) bir araya toplar.
- Gelen her olay ve giden her işlem, izin yoksa kapalı kalan bir kapıdan geçer; telefon numaraları
  LID’lerle eşleştirilir. Bilinmeyen LID’ler bellekte en çok 10 dakika tutulur, izinli bir üyeye
  ait çıkmazsa atılır.
- Her agent’ın kendi token’ı (yalnızca parmak izi saklanır), proje kapsamı ve okuma ya da okuma ve
  yazma izni vardır. Token’lar iptal edilebilir.
- `127.0.0.1` üzerinde Streamable HTTP ile çalışan MCP sunucusu ve yalnızca stdio destekleyen
  istemciler için `pigeonholed mcp-stdio` köprüsü.
- MCP araçları: `hello` (ilk çağrı olması zorunlu), `list_projects`, `open_monitor`,
  `wait_for_messages`, `close_monitor`, `get_history`, `fetch_history`, `get_media`, `send_message`,
  `send_reaction`, `send_media`, `mark_read`. Bir sohbeti hedefleyen her araç, `list_projects`
  aracının verdiği `chat` değerini alır. Gönderme ve mesaj işlemleri, üzerinde çalıştıkları `chat`
  ve `message_id` değerlerini bildirir.
- `open_monitor`, bir mesaj kimliğinden ya da zamandan (`since`) sonraki kayıtlı mesajları yeniden
  verebilir ve hesabın kendi mesajlarını gizleyebilir (`include_own: false`). `wait_for_messages`,
  kalınan yerden sürdürmek için bir `cursor` döndürür.
- Kapatılamayan hız sınırları (varsayılan: agent başına dakikada 6 ve saatte 60, sohbet başına
  saatte 20, hesap başına 24 saatte 200), “yazıyor” göstergesiyle 1–3 saniyelik rastgele gecikme ve
  uygulama yeniden başlasa da süren acil durdurma.
- Yalnızca ekleme yapılabilen etkinlik kaydı: her MCP çağrısı, gönderim, monitör, proje, üye, agent
  ve bağlantı olayı yazılır.
- Veri saklama: mesajlar ve medya 30 gün, etkinlik kaydı 90 gün (değiştirilebilir).
- Her açılışta yeni bir token kullanan, `Host` ve `Origin` başlıklarını denetleyen yerel kontrol
  API’si.
- Apple Silicon ve Intel için imzalı ve Apple tarafından onaylanmış (notarized) DMG’ler, ayrıca
  imzalı uygulama içi güncellemeler. Hepsi GitHub Actions’ta derlenir.
- Mac’te ek araç ya da model isteyen özellikler için eklenti sistemi. Kapalı gelir, yeni Eklentiler
  sayfasından açılır. Bütün eklentiler kapalıyken araçlar ve olaylar değişmez.
- Ses ve video yazıya dökme eklentisi: whisper.cpp ve ffmpeg ile bilgisayarınızda yazıya döker
  (kurulu olanı bulur ya da dosyayı siz seçersiniz, kendiliğinden bir şey kurulmaz). Sürümü sabit ve
  parmak izi denetlenen model indirme, proje bazında seçim, her bölümü kendi diliyle veren video
  bölümleri, isteğe bağlı anahtar kareler ve seslendirilen bir örnekle deneme içerir.
- MCP: `get_transcript` ve `transcribe` araçları, `get_media` için `keyframe` seçeneği, monitörde
  `processing`, `transcript` ve `transcript_failed` olayları.
- Hassas verileri maskeleme (Ayarlar → Gizlilik): agent’ların okuduğu her şeyde (monitör olayları,
  geçmiş, yazıya dökümler) IBAN, TCKN ve kart numaralarını (sağlama hanesi tutanları), isterseniz
  telefon numaralarını ve e-posta adreslerini de gizler. Her alfabenin rakamlarını ve boşluk, nokta,
  tire ya da eğik çizgiyle bölünmüş numaraları tanır. Saklanan veri hiç değişmez; kayda yalnızca kaç
  değerin maskelendiği yazılır.
- Kelime uyarıları (Ayarlar → Uyarılar): sizin belirlediğiniz kelimeler ve ifadeler. Büyük küçük
  harfe ve aksana bakılmaz (Türkçe harflere uygun), tam kelime olarak ya da her yerde aranır,
  istenirse tek projeyle sınırlanır. Eşleşen olaylar `alert.keywords` taşır, `open_monitor` aracı
  `alerts_only` alır. İsteğe bağlı bildirimde yalnızca sohbetin adı ve kelime görünür; eşleşmeler
  kayda kelimenin kimliğiyle yazılır.
- `get_history`, `since` ya da `days` (1–30) alır. Yeni `fetch_history` aracı, izinli bir sohbetin
  eski mesajlarını bağlı telefondan ister (isteğe bağlı geçmiş eşitleme); monitörde
  `history_filled` ve `history_fill_failed` olaylarını üretir. Agent başına saatte en çok 3 kez.
- Etkinlik sayfası yazıya dökümleri rozetle işaretler; menü çubuğu paneli o sırada yazıya dökülen
  mesajların sayısını gösterir.
- Etkinlik raporu (Rapor sayfası ve menü çubuğu panelinde bir satır): bugün, dün, son 7 gün ya da
  seçtiğiniz aralık. Özet sayılar, saatlik ya da günlük grafik, etkinlik kaydını süzülmüş açan agent
  ve sohbet satırları, CSV kopyalama ve isteğe bağlı gün sonu özeti bildirimi içerir. Yalnızca
  etkinlik kaydından üretilir (sayılar, içerik asla); kayda zamana göre bir dizin eklendi.
- Süreli agent erişimi: bağlantıyı onaylarken ya da token oluştururken 1 saat, 8 saat, bugünün
  sonuna kadar, 7 gün, bir tarih ve saat ya da süresiz seçersiniz. Agent’lar sayfası kalan süreyi
  gösterir; süre uzatılabilir, kısaltılabilir ya da kaldırılabilir. Süresi dolan agent hemen
  reddedilir, ardından erişimi kaldırılır (token’ları silinir, monitörleri kapanır, kayda yazılır).
  Bu, uygulama açılırken de yapılır.
- Sessiz saatler (Ayarlar → Sessiz saatler): agent’ların ne zaman gönderebileceğini ya da
  gönderemeyeceğini belirleyen haftalık plan (yerel saat, aralıklar gece yarısını geçebilir).
  Kapalıyken gelen gönderim, açılış saati bildirilerek reddedilir ya da isterseniz sıraya alınır ve
  gönderim açılınca gider (o anda yeniden denetlenir, yeniden başlatmada korunur, 72 saatte geçersiz
  olur, iptal edilebilir, kayda içeriksiz yazılır). `hello` durumu bildirir; menü çubuğu paneli
  “09.00 saatine kadar sessiz saatler” gibi bir satır gösterir.
- Tasarım: logonun renklerinden bir Pigeonhole teması (açık ve koyu, kontrastı denetlenmiş), her
  etkinlik türü ve durumu için ayrı bir Lucide simgesi ve rengi, küçük çizgi grafikler, etkinlik
  dağılımı çubuğu ve gönderim sınırı çubukları. Etkinlik kaydına ve Rapora Dışa aktar eklendi
  (seçtiğiniz dosyaya UTF-8 BOM’lu CSV ya da JSON; yalnızca sayılar ve üst veri, mesaj içeriği asla).
- Windows 10/11 (x64) desteği: görev çubuğu hangi kenarda olursa olsun paneli simgesinin yanında
  açan ve simgesi açık ya da koyu görev çubuğuna uyan bir sistem tepsisi uygulaması; yalnızca sizin
  kullanıcınıza kurulan NSIS kurulum dosyası ve imzalı uygulama içi güncellemeler (`latest.json`
  içinde `windows-x86_64`); `%LOCALAPPDATA%\Pigeonhole` altında veriler; Windows Kimlik Bilgileri
  Yöneticisi’nde token’lar; bağlanan programı TCP tablosundan ve Authenticode imzasından tanıma
  (`verified_publisher`, `os_system`); `whisper-cli.exe` ve winget’in ffmpeg’iyle Job Object içinde
  yazıya dökme; Windows’ta Windows terimlerini kullanan arayüz metinleri. Kurulum dosyasının kod
  imzası yoktur, bu yüzden SmartScreen ilk açılışta uyarabilir.
- Onaydan sonra agent’ın projelerini düzenleme (Agent’lar sayfası, `PUT /api/agents/{id}/projects`):
  agent yeni listeyi bir sonraki çağrısında görür, çıkarılan projelerdeki monitörleri hemen kapanır,
  değişiklik kayda yazılır (`agent.projects`, yalnızca proje kimlikleri).
- Yenilenen kenar çubuğu: gruplanmış menü (Genel bakış, Erişim, Kurulum), bulunduğunuz sayfada gök
  mavisi vurgu, sayı rozetleri, WhatsApp bağlantısını ve acil durdurma kısayolunu gösteren durum
  kartı.
- İletişim pencereleri başlığını ve düğmelerini hep görünür tutar, kısa pencerede yalnızca içeriği
  kayar.
- Kontrol API’sine `POST /api/shutdown` eklendi; uygulama arka plan servisini bununla düzgünce
  durdurur.
- Sistem bildirimleri isteğe bağlıdır: Ayarlar → Bildirimler → Sistem bildirimlerini göster (kapalı
  gelir, ayarın adı `system_notifications`) macOS’tan izin ister ve bildirimlere izin verilip
  verilmediğini gösterir. Bağlantı istekleri, kelime uyarıları ve gün sonu özeti yalnızca bu ayar
  açıkken bildirim gönderir. Menü çubuğundaki nokta yalnızca sizi bekleyen bir şey varken görünür
  (bekleyen istek, acil durdurma açık, WhatsApp bağlı değil).
- macOS menü çubuğu paneli öndeki uygulamayı değiştirmeden, bulunduğunuz alandaki tam ekran
  uygulamaların üzerinde açılır; sizi masaüstüne geçirmez.
- Sessiz saatler ve acil durdurma nedeniyle verilen retler, agent’a yeniden denememesini söyler
  (“Sending is paused by quiet hours until 09:00 (Europe/Istanbul) … Do not retry before then.”).
- Yalnızca GNU Genel Kamu Lisansı sürüm 3 altında yayımlanır (GPL-3.0-only).
