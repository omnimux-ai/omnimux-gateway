/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
// fork: teks Bahasa Indonesia untuk halaman masuk Agent, selaras dengan cli/README.md.

import {
  AGENT_PATHS,
  EXAMPLE_TIKTOK_URL,
  type AgentCard,
  type AgentDoctorCheckRow,
  type AgentPageContent,
  type AgentSkillId,
  type AgentStep,
  type AgentTryCase,
} from '../content'

const CLI_STEPS: AgentStep[] = [
  {
    title: 'Pasang CLI',
    command: 'npm install -g @omnimux/cli',
    body: 'Disarankan lewat npm agar 20 skills ikut terpasang. Biner mandiri install.sh tidak menyertakan folder skill/.',
  },
  {
    title: 'Masuk dengan split-flow auth',
    command:
      'omnimux login --no-wait\n# Setelah setujui di browser:\nomnimux login --resume <flow_id>',
    body: 'Login perangkat menyimpan PAT akun (pat_...). Token juga dapat dikelola melalui halaman kunci konsol.',
    action: { label: 'Kelola kunci konsol', href: '/keys' },
  },
  {
    title: 'Cek doctor dan MCP lokal',
    command: 'omnimux doctor\nomnimux setup --host claude --dry-run',
    body: 'Periksa jalur instalasi, format PAT, symlink skill, koneksi gateway, serta pratinjau config MCP.',
  },
]

const SKILL_STEP: AgentStep = {
  title: 'Pasang Core skills',
  command:
    'npm install -g @omnimux/cli && omnimux skill install --user --target claude',
  body: 'Memasang 9 Core skills ke direktori host pilihan secara default. Tambahkan --profile all untuk ke-20 skills.',
}

const CORE_CARDS: AgentCard[] = [
  {
    title: 'Riset & ekstrak MP4 8 platform',
    body: 'Ambil metrik kreator di 7 platform dan ekstrak MP4 yang dapat diputar dari 8 platform.',
    mock: {
      type: 'checklist',
      rows: [
        { label: 'Platform metrik', value: 'yt tt rd x xhs dy ig' },
        { label: 'Ekstraksi MP4', value: '8 platform MP4 siap putar' },
        { label: 'Linimasa', value: '0:02 / 0:11 / 0:24' },
        { label: 'Verifikasi', value: 'H.264 Ready', accent: true },
      ],
    },
  },
  {
    title: 'Buat video pendek',
    body: 'Ubah naskah atau storyboard menjadi video produk singkat sesuai batas spesifikasi model.',
    mock: {
      type: 'prompt',
      text: 'Generate a 30s TikTok product video from storyboard…',
      icon: 'video',
    },
  },
  {
    title: 'Buat gambar AI',
    body: 'Hasilkan visual e-commerce dan poster produk dengan --request-id idempoten minimal 8 karakter.',
    mock: {
      type: 'prompt',
      text: 'Studio skincare serum product shot, clean light…',
      icon: 'img',
    },
  },
  {
    title: 'AI Influencer Studio',
    body: 'Desain karakter, styling busana, video bicara, serta pemeriksaan video inspect.',
    mock: { type: 'voice' },
  },
  {
    title: 'Upscale HD & inspeksi klip',
    body: 'Periksa kejernihan video sumber lalu jalankan upscale HD agar siap tayang.',
    mock: { type: 'chips', chips: ['video inspect', 'styling', 'Upscale HD'] },
  },
  {
    title: 'TikTok Direct & Inspiration',
    body: 'Cek kuota kursi tiktok_direct, kirim draf ke kotak masuk kreator, dan terbitkan tautan Inspiration.',
    mock: {
      type: 'publish',
      rows: [
        {
          title: 'Cek kursi tiktok_direct',
          meta: '@studio_showcase / seats_vacant: 1',
          status: 'Ready',
        },
        {
          title: 'Tautan Inspiration',
          meta: 'omnimux.ai/s/insp_demo01',
          status: 'Published',
        },
      ],
      chips: ['Draf tiktok_direct', 'Kuota kursi', 'Katalog Inspiration'],
    },
  },
]

const SKILL_EXTRA_CARDS: AgentCard[] = [
  {
    title: 'Rekreasi video referensi',
    body: 'Bedah hook dan ritme video viral, lalu buat ulang sesuai produk Anda.',
    mock: {
      type: 'chips',
      chips: ['recreate analyze', 'Bedah hook', 'Pratinjau dry-run'],
    },
  },
  {
    title: 'Pembuat carousel TikTok',
    body: 'Susun sampul, poin per slide, dan draf foto untuk tiktok_direct.',
    mock: { type: 'chips', chips: ['Sampul', 'Teks per slide', 'Draf foto'] },
  },
]

const DOCTOR_CHECKS: AgentDoctorCheckRow[] = [
  {
    id: 'cli',
    status: 'pass',
    detail:
      'Mendeteksi jalur npm global, source, atau binary serta runtime Node',
  },
  {
    id: 'auth',
    status: 'pass',
    detail: 'Memeriksa format PAT akun dan mencegah salah isi kunci sk-',
  },
  {
    id: 'skills',
    status: 'warn',
    detail: 'Mendeteksi selisih host dan symlink putus dangling_link',
  },
  {
    id: 'gateway',
    status: 'pass',
    detail: 'Menguji /api/status dan /api/user/self (mendukung --offline)',
  },
]

const SKILL_SUMMARIES: Record<AgentSkillId, string> = {
  omnimux: 'Router inti, split-flow auth, token, doctor, setup, dan stdio MCP',
  'omnimux-research':
    'Metrik 7 platform & ekstraksi MP4 siap putar dari 8 platform',
  'omnimux-influencer':
    'Desain avatar, styling, video, upscale HD, dan video inspect',
  'omnimux-social':
    'Kuota kursi tiktok_direct, draf kotak masuk, dan berbagi Inspiration',
  'recreate-viral-video':
    'Analisis klip viral dan rekreasi terstruktur untuk produk Anda',
  'video-analysis': 'Transkrip, komentar audiens, dan struktur hook pembuka',
  'video-creation': 'Cari model video, kirim tugas, dan pantau status asinkron',
  'image-creation': 'Cari model gambar dan buat visual pemasaran produk',
  'slideshow-creation':
    'Rancang carousel foto TikTok dan draf kotak masuk kreator',
  'video-script-creation':
    'Susun naskah video pendek berkonversi tinggi dan variasi hook',
  'video-prompt-generation':
    'Format prompt video sesuai kontrak spesifikasi model aktif',
  'ugc-commerce-video-skill':
    'Produksi video ulasan UGC konsisten bersama persona digital',
  'video-storyboard': 'Rancang komposisi multi-shot dan transisi adegan video',
  'video-storyboard-planning':
    'Susun daftar pengambilan gambar dan alur video komersial',
  'social-card': 'Buat kartu informasi sosial media yang rapi dan mudah dibaca',
  'image-recreation': 'Unggah foto produk referensi dan rekreasi adegan studio',
  'product-image-set':
    'Rencanakan rangkaian foto produk untuk berbagai skenario',
  'multi-angle-product-image':
    'Render detail produk multi-sudut dengan pencahayaan seragam',
  'a-plus-content':
    'Rancang struktur visual A+ untuk halaman detail e-commerce',
  infographic: 'Buat infografik perbandingan spesifikasi resolusi tinggi',
}

const TRY_CASES: AgentTryCase[] = [
  {
    label: 'Ekstrak MP4 8 platform & bedah hook',
    prompt: `Ambil transkrip hook dan simpan MP4 siap putar: ${EXAMPLE_TIKTOK_URL}`,
    trace: `$ omnimux research transcript "${EXAMPLE_TIKTOK_URL}"\n$ omnimux research video \\\n  "${EXAMPLE_TIKTOK_URL}" --output ./ref.mp4\n-> Hook: Kontras masalah (00:00 - 00:03)\n-> Video: Tersimpan ./ref.mp4 (MP4 H.264)`,
  },
  {
    label: 'Styling, video inspect & upscale HD',
    prompt:
      'Periksa kejernihan klip, pratinjau styling, lalu jalankan upscale HD',
    trace:
      '$ omnimux influencer video inspect --video ./clip.mp4 --mode motion\n$ omnimux influencer styling create --subject ./portrait.png --template costume=costume-smart-trench:default --dry-run\n$ omnimux influencer upscale create --media-type video --source-task tsk_102 --request-id upscale-001 --yes\n-> request-id=upscale-001 (kunci idempoten >=8 karakter diterima)',
  },
  {
    label: 'Kuota tiktok_direct & draf kotak masuk',
    prompt: 'Cek kuota kursi aktif dan kirim final.mp4 sebagai draf TikTok',
    trace:
      '$ omnimux social seats\n-> seats_purchased: 2, seats_occupied: 1, seats_vacant: 1\n$ omnimux social post --provider tiktok_direct --accounts 12 --file ./final.mp4 --is-aigc=true --idempotency-key tt-draft-001\n-> Terkirim ke kotak masuk draf resmi TikTok',
  },
  {
    label: 'Cari katalog Inspiration & bagikan',
    prompt: 'Telusuri templat publik terpopuler dan terbitkan tautan berbagi',
    trace:
      '$ omnimux inspiration public --type video --sort hot --page-size 5\n$ omnimux inspiration publish --category product-ads --title "Studio bottle" --prompt ./prompt.txt --media ./final.mp4 --expire 3days\n-> share_url: https://omnimux.ai/s/insp_demo01',
  },
]

const FAQ: { q: string; a: string }[] = [
  {
    q: 'Mengapa npm lebih disarankan daripada install.sh saat memakai Skills?',
    a: 'npm install -g @omnimux/cli sudah membundel 20 skills datar (9 Core + 11 Library). Biner tunggal dari install.sh tidak menyertakan folder skill/.',
  },
  {
    q: 'Apa beda OMNIMUX_ACCESS_TOKEN dengan API key sk-?',
    a: 'OMNIMUX_ACCESS_TOKEN diisi PAT akun (pat_..., didapat lewat omnimux login --no-wait). Kunci model sk- diselesaikan di memori oleh omnimux tokens.',
  },
  {
    q: 'Berapa banyak skills yang dipasang secara default?',
    a: 'omnimux skill install --user --target <host> hanya memasang 9 Core skills agar konteks agent tetap ringkas. Gunakan --profile all untuk semua 20 atau --only <id>.',
  },
  {
    q: 'Apa itu https://omnimux.ai/agents.md?',
    a: 'Panduan onboarding terstruktur untuk AI agent. Berikan URL tersebut ke Claude Code, Codex, atau Cursor agar agent memasang CLI, menyinkronkan skills, dan menjalankan doctor.',
  },
  {
    q: 'Apakah server MCP jarak jauh tersedia?',
    a: 'Tersedia keduanya: hubungkan klien OAuth 2.1 PKCE ke https://omnimux.ai/api/mcp dengan filter ?toolsets= serta batas kredit, atau jalankan omnimux mcp serve secara lokal.',
  },
  {
    q: 'Apakah ada biaya tambahan?',
    a: 'Tidak ada langganan bulanan; CLI, skills, dan MCP lokal tidak menambah biaya terpisah. Pemakaian menggunakan saldo akun yang sama (paket uji coba berbayar dan kredit per pemakaian).',
  },
  {
    q: 'Platform riset, peningkatan video, dan alur kirim apa yang didukung?',
    a: 'Riset mendukung metrik 7 platform dan ekstraksi MP4 siap putar dari 8 platform; peningkatan berfokus pada video inspect dan upscale HD; pengiriman TikTok memakai tiktok_direct untuk cek kursi dan draf kotak masuk.',
  },
  {
    q: 'Bagaimana mengecek kendala setelah pemasangan?',
    a: 'Jalankan omnimux doctor untuk mengaudit jalur CLI, format PAT, symlink putus, dan konektivitas gateway; gunakan omnimux skill update --user untuk menyinkronkan ulang.',
  },
]

const SHELL = {
  stepLabel: 'Penyiapan',
  hostAria: 'Pilih host Agent lokal',
  hostCustomLabel: '--dir kustom',
  hostPathLabel: 'Direktori skill tujuan dan flag CLI',
  hostMcpLabel: 'Mode host & panduan penyiapan',
  hostMcpNotes: {
    claude:
      'Default HTTP OAuth 2.1 native (14 alat), dilengkapi bridge stdio lokal 18 alat',
    codex:
      'Default codex mcp add native (14 alat), dilengkapi bridge stdio lokal 18 alat',
    cursor:
      'Konfigurasikan Streamable HTTP jarak jauh di mcp.json atau gabungkan stdio lokal lewat setup',
    workbuddy:
      'Gunakan omnimux setup --host workbuddy untuk 18 alat terkurasi (di bawah batas 80) + skills',
    openclaw:
      'Paling cocok memakai @omnimux/cli, sinkron --target auto, dan alur skrip',
    custom:
      'Hubungkan via https://omnimux.ai/api/mcp atau jalankan omnimux mcp serve di folder mana saja',
  },
  agentPromptTitle: 'Minta agent membaca agents.md untuk memilih jalur',
  agentPromptTag: 'GET /agents.md',
  agentPromptTemplate:
    'Baca https://omnimux.ai/agents.md lalu siapkan OmniMux untuk {host}: pakai Remote HTTP OAuth 2.1 jika didukung native, stdio lokal @omnimux/cli (18 alat) untuk desktop, atau CLI + Skills ({targetArg}) di terminal, lalu verifikasi koneksi.',
  binaryNote:
    'Catatan: Biner mandiri install.sh mengecualikan folder skill/; gunakan npm install -g @omnimux/cli bila memakai skills.',
  tokenNote:
    'Jangan masukkan kunci model sk- ke OMNIMUX_ACCESS_TOKEN; masuk lewat omnimux login dan verifikasi dengan omnimux doctor.',
  compatTitle: 'Mendukung agent lokal utama',
  compatLead:
    'Penyiapan terarah untuk Claude Code, Codex, Cursor, WorkBuddy, dan OpenClaw dengan stdio MCP lokal.',
  flowLabels: {
    agents: 'Agent lokal kamu',
    hub: 'OmniMux CLI / Skills',
    caps: 'Kapabilitas produksi nyata',
  },
  diagTitle: 'Diagnostik & stdio MCP lokal',
  diagLead:
    'Jalankan omnimux doctor untuk mengecek kredensial dan symlink, atau atur stdio MCP lokal lewat omnimux setup.',
  doctorTitle: 'Pemeriksaan omnimux doctor',
  doctorCols: { check: 'Item', status: 'Status', detail: 'Yang diverifikasi' },
  doctorChecks: DOCTOR_CHECKS,
  mcpTitle: 'Penyiapan stdio MCP lokal',
  mcpLead: 'Perintah pratinjau dan setup aman untuk host aktif:',
  mcpNote:
    'omnimux mcp tools --read-only mengecualikan aksi rahasia dan instalasi rekursif sambil membuka alat bisnis dan omnimux://skills/*.',
  catalogTitle: '20 skills datar (9 Core / 11 Library)',
  catalogLead:
    '9 Core skills terpasang default agar konteks tetap ringkas; muat 11 Library lainnya sesuai kebutuhan lewat --only.',
  catalogTabs: {
    core: 'Core default (9)',
    library: 'Library opsional (11)',
    all: 'Semua skills (20)',
  },
  catalogTierChips: { core: 'Core', library: 'Library' },
  catalogDetailLabels: {
    install: 'Perintah pasang untuk host ini',
    cli: 'Perintah CLI terkait',
    tierCore: 'CORE (DEFAULT)',
    tierLibrary: 'LIBRARY (OPSIONAL)',
  },
  skillSummaries: SKILL_SUMMARIES,
  coreTitle: 'Kapabilitas yang tersedia',
  coreLead:
    'Seluruh kemampuan didukung rute langsung di CLI: ekstraksi MP4 8 platform, Influencer Studio, upscale, tiktok_direct, dan Inspiration.',
  copy: 'Salin',
  copied: 'Tersalin',
  kindAria: 'Masuk Agent',
  kindMcp: 'MCP',
  kindCli: 'CLI',
  kindSkills: 'Skills',
  mcpSection: {
    title: 'Streamable HTTP Terkelola & Bridge Stdio Lokal',
    lead: 'Hubungkan klien tanpa instalasi lewat OAuth 2.1 PKCE (14 alat dalam 7 toolset), atau jalankan bridge stdio @omnimux/cli untuk 18 alat domain terkurasi serta resource skill.',
    remoteTab: 'HTTP Jarak Jauh (OAuth 2.1)',
    stdioTab: 'Bridge Stdio Lokal',
    endpointLabel: 'Endpoint server MCP',
    configLabel: 'Cuplikan konfigurasi klien',
    stdioInspectLabel: 'Periksa daftar alat CLI & skills stdio lokal',
    readOnlyFilter: 'Khusus alat baca-saja',
    allToolsets: 'Semua toolset (7)',
    toolCountLabel: 'Alat aktif: {count}',
    readOnlyBadge: 'Baca-saja',
    writeBadge: 'Tulis / Berbayar',
    anyGrantScope: 'Setiap grant OAuth terautentikasi',
    stdioToolsetNote:
      'Stdio lokal (omnimux mcp serve) default ke 18 alat domain terkurasi (tetap menyertakan omnimux_assets_catalog/list/resolve) serta resource omnimux://skills/*, mendukung --toolsets dan --read-only (atau --surface full untuk semua leaf CLI); untuk HTTP jarak jauh pakai ?toolsets=.',
    remoteReadOnlyNote:
      'Pada HTTP jarak jauh, izin baca-saja dikontrol lewat cakupan OAuth yang disetujui di /oauth/consent.',
    oauthHint:
      'Koneksi jarak jauh diautentikasi lewat OAuth 2.1 PKCE di /oauth/consent dengan batas kredit per permintaan & harian yang dapat dicabut kapan saja di /security.',
    securityLinkLabel: 'Kelola klien terhubung',
    stdioAuthHint:
      'Stdio lokal memakai PAT akun dari omnimux login (OMNIMUX_ACCESS_TOKEN) tanpa alur persetujuan OAuth browser.',
    keysLinkLabel: 'Kelola kunci konsol',
    toolsets: {
      account: {
        label: 'account',
        summary:
          'Membaca profil akun, saldo kredit dompet, dan riwayat penggunaan.',
      },
      media: {
        label: 'media',
        summary:
          'Melihat daftar model aktif, estimasi biaya, unggah aset, dan pantau tugas.',
      },
      influencer: {
        label: 'influencer',
        summary:
          'Mengelola aset karakter digital, memulai generasi, dan menganalisis video.',
      },
      inspiration: {
        label: 'inspiration',
        summary:
          'Menelusuri template inspirasi publik dan contoh skrip kreatif.',
      },
      social: {
        label: 'social',
        summary: 'Melihat kursi akun TikTok aktif dan mengirim draf postingan.',
      },
      research: {
        label: 'research',
        summary: 'Mengambil analitik kreator, transkrip video, dan tautan MP4.',
      },
      relay: {
        label: 'relay',
        summary:
          'Menjalankan relay model AI sesuai batas grant dan API key terikat.',
      },
    },
    tools: {
      omnimux_account_info:
        'Mengambil profil akun, tier, dan sisa saldo kredit.',
      omnimux_usage_logs:
        'Membaca catatan pemakaian permintaan dan konsumsi kredit.',
      omnimux_models_list:
        'Menampilkan model teks, gambar, audio, dan video yang aktif.',
      omnimux_estimate_cost:
        'Memperkirakan biaya kredit sebelum memulai tugas generasi.',
      omnimux_file_upload:
        'Mengunggah file media input dan memperoleh referensi gateway.',
      omnimux_task_get:
        'Memantau status serta hasil tugas generasi media asinkron.',
      omnimux_influencer_assets:
        'Menampilkan daftar karakter digital dan slot gaya tersimpan.',
      omnimux_influencer_create:
        'Memulai tugas pembuatan gambar atau video AI Influencer.',
      omnimux_influencer_analyze:
        'Menganalisis struktur dan ciri visual video referensi.',
      omnimux_inspiration:
        'Mencari referensi inspirasi publik dan hook konten.',
      omnimux_social_accounts:
        'Menampilkan kursi akun sosial terhubung dan kuotanya.',
      omnimux_social_post:
        'Mengirim draf video atau karosel ke kotak masuk akun TikTok terhubung.',
      omnimux_research:
        'Mengambil metrik kreator lintas platform, teks video, dan MP4.',
      omnimux_relay_execute:
        'Menjalankan inferensi model via gateway dalam batas kredit.',
    },
    stdioAllToolsets: 'Default terkurasi (18)',
    stdioSurfaceFullToggle: 'Sertakan perintah tambahan (--surface full)',
    stdioFullSurfaceNote:
      'Default hanya menampilkan 18 alat domain terkurasi agar klien seperti WorkBuddy tetap aman di bawah batas 80 alat. Aktifkan --surface full untuk seluruh CLI atau saring dengan --toolsets (gabungkan hosted dengan daftar default bila perlu).',
    stdioToolsets: {
      account: {
        label: 'Akun & Model',
        summary:
          'Cek identitas akun, log penggunaan, dan daftar model aktif (baca-saja).',
      },
      media: {
        label: 'Media & Tugas',
        summary:
          'Unggah file lokal, pantau tugas asinkron, dan baca halaman web.',
      },
      assets: {
        label: 'Pustaka Aset',
        summary:
          'Jelajahi, daftar, dan selesaikan entri aset kreator terpisah (baca-saja).',
      },
      influencer: {
        label: 'AI Influencer',
        summary:
          'Lihat aset karakter serta mulai pembuatan atau analisis video.',
      },
      inspiration: {
        label: 'Inspirasi',
        summary: 'Jelajahi referensi inspirasi publik atau bagikan tautan.',
      },
      social: {
        label: 'Kirim TikTok',
        summary:
          'Cek kuota tiktok_direct dan kirim draf ke kotak masuk TikTok.',
      },
      research: {
        label: 'Riset Kreator',
        summary:
          'Ambil metrik 7 platform, transkrip, dan tautan MP4 8 platform.',
      },
      relay: {
        label: 'Relay Model',
        summary:
          'Jalankan inferensi model terpadu dalam batas kredit OAuth atau PAT.',
      },
      hosted: {
        label: 'Hosted Tambahan (opsional)',
        summary:
          'Menggunakan --toolsets hosted hanya menampilkan 2 alat opsional ini; gabungkan dengan koma atau pakai --surface full untuk tetap menyertakan default.',
      },
    },
    stdioTools: {
      omnimux_account_info:
        'Ambil identitas akun, paket, dan sisa saldo kredit (baca-saja).',
      omnimux_usage_logs:
        'Baca riwayat permintaan terbaru dan pemakaian kredit (baca-saja).',
      omnimux_models_list:
        'Tampilkan model teks, gambar, audio, dan video aktif (baca-saja).',
      omnimux_file_upload:
        'Unggah media lokal dan peroleh referensi berkas gateway.',
      omnimux_task_get:
        'Pantau status dan hasil tugas generasi asinkron (baca-saja).',
      omnimux_web_read:
        'Ekstrak teks bersih dan metadata halaman web (baca-saja).',
      omnimux_assets_catalog:
        'Lihat kategori katalog aset dan ringkasan jumlahnya (baca-saja).',
      omnimux_assets_list:
        'Daftar aset lokal atau cloud yang cocok dengan filter (baca-saja).',
      omnimux_assets_resolve:
        'Selesaikan ID aset menjadi tautan berkas siap pakai (baca-saja).',
      omnimux_influencer_assets:
        'Tampilkan daftar karakter digital dan slot tersimpan (baca-saja).',
      omnimux_influencer_create:
        'Mulai tugas pembuatan gambar, styling, atau video AI Influencer.',
      omnimux_influencer_analyze:
        'Analisis struktur hook dan pola visual video referensi.',
      omnimux_inspiration_browse:
        'Jelajahi katalog inspirasi publik dan ide konten (baca-saja).',
      omnimux_inspiration_publish:
        'Publikasikan hasil karya ke halaman berbagi Inspiration.',
      omnimux_social_accounts:
        'Tampilkan kursi akun TikTok terhubung dan sisa kuota (baca-saja).',
      omnimux_social_post:
        'Kirim draf video atau karosel ke kotak masuk akun TikTok.',
      omnimux_research:
        'Ambil metrik kreator, transkrip, dan MP4 dari 8 platform (baca-saja).',
      omnimux_relay_execute:
        'Jalankan inferensi model via gateway dalam batas kredit.',
      omnimux_hosted_read:
        'Grup opsional: panggilan baca-saja hosted tambahan (baca-saja).',
      omnimux_hosted_write:
        'Grup opsional: operasi tulis dan kirim hosted tambahan.',
    },
  },
  trackBridge: {
    label: 'Tiga jalur terpadu',
    links: [
      {
        kind: 'cli' as const,
        title: 'CLI & Diagnostik (@omnimux/cli)',
        summary:
          'Jalankan skrip terminal, cek omnimux doctor, dan alur kerja terautomasi.',
      },
      {
        kind: 'skills' as const,
        title: 'Agent Skills (9 Core + 11 Library)',
        summary:
          'Sinkronkan panduan alur kerja ringkas ke direktori skill lokal agent.',
      },
    ],
  },
  ctaTitle: 'Siap menghubungkan alur kerja Agent',
  ctaBody: 'Arahkan agent ke /agents.md atau kelola token akun di konsol.',
  ctaButton: 'Kelola kunci konsol',
  agentsGuideLabel: 'Buka agents.md',
  faqTitle: 'Pertanyaan umum',
}

const MCP_STEPS: AgentStep[] = [
  {
    title: 'Hubungkan endpoint atau bridge',
    command:
      'claude mcp add --transport http omnimux https://omnimux.ai/api/mcp',
    body: 'Klien modern langsung memakai Streamable HTTP tanpa instalasi; lingkungan lokal dapat menjalankan omnimux mcp serve.',
  },
  {
    title: 'Setujui izin & batas kredit',
    command: 'https://omnimux.ai/oauth/consent',
    body: 'Lewat layar OAuth 2.1 PKCE, pilih izin dari 14 ruang lingkup, ikat API key penagihan, dan batasi kredit per permintaan/hari.',
    action: { label: 'Klien MCP terhubung', href: '/security' },
  },
  {
    title: 'Verifikasi alat aktif',
    command: 'claude mcp get omnimux\nomnimux mcp tools --surface curated',
    body: 'HTTP jarak jauh menyediakan 14 alat di 7 ?toolsets=; stdio lokal default menyediakan 18 alat domain terkurasi dan omnimux://skills/* (--toolsets, --read-only, atau --surface full).',
  },
]

export const id: Record<'mcp' | 'cli' | 'skills', AgentPageContent> = {
  mcp: {
    ...SHELL,
    agentPromptTemplate:
      'Baca https://omnimux.ai/agents.md lalu hubungkan {host} ke OmniMux MCP: utamakan Remote HTTP OAuth 2.1 di https://omnimux.ai/api/mcp bila didukung native, atau gunakan stdio lokal @omnimux/cli (18 alat terkurasi), lalu verifikasi daftar alat.',
    path: AGENT_PATHS.id.mcp,
    title: 'OmniMux MCP | HTTP OAuth 2.1 & Bridge Stdio Lokal',
    description:
      'Hubungkan Claude Code, Cursor, Codex, dan WorkBuddy ke https://omnimux.ai/api/mcp via OAuth 2.1 (7 toolset, 14 alat) atau jalankan omnimux mcp serve lokal.',
    badge: 'MCP Streamable HTTP / OAuth 2.1 PKCE',
    h1: 'Hubungkan klien AI Anda langsung melalui OmniMux MCP',
    subtitle:
      'Streamable HTTP dengan batas kredit OAuth 2.1 (14 alat di 7 toolset), dilengkapi bridge stdio @omnimux/cli untuk 18 alat domain terkurasi dan resource skill.',
    compatLead:
      'Mendukung Claude Code, Codex, Cursor, WorkBuddy, dan OpenClaw melalui HTTP jarak jauh OAuth 2.1 atau bridge stdio lokal.',
    steps: MCP_STEPS,
    hubTitle: 'OmniMux MCP',
    hubSub: 'HTTP OAuth 2.1 / Stdio Lokal',
    flowCaps: [
      {
        title: 'Persetujuan OAuth 2.1 PKCE',
        body: 'Izin granular, batas kredit, dan pencabutan cepat di /security',
      },
      {
        title: 'Filter sesuai mode',
        body: 'Saring HTTP jarak jauh via ?toolsets= dan stdio via --toolsets, --read-only, atau --surface',
      },
      {
        title: 'HTTP cloud & stdio lokal',
        body: '14 alat OAuth di /api/mcp atau 18 alat terkurasi & skills via mcp serve',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: 'Alur alat MCP',
    tryHeading: 'Pemanggilan alat dengan batas biaya terkontrol',
    tryBody:
      'Tinjau alur eksekusi alat MCP nyata untuk riset, kreasi, dan pengiriman draf.',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
  cli: {
    ...SHELL,
    trackBridge: {
      label: 'Tiga jalur terpadu',
      links: [
        {
          kind: 'mcp' as const,
          title: 'Protokol MCP (14 / 18 alat)',
          summary:
            'Hubungkan Claude Code, Codex, dan WorkBuddy via HTTP OAuth 2.1 atau stdio lokal.',
        },
        {
          kind: 'skills' as const,
          title: 'Agent Skills (20 Paket)',
          summary:
            'Sinkronkan 9 Core + 11 Library ke direktori skill lokal milik agent.',
        },
      ],
    },
    path: AGENT_PATHS.id.cli,
    title: 'OmniMux CLI | Riset, Influencer AI & TikTok',
    description:
      'Pasang @omnimux/cli untuk ekstrak MP4 8 platform, styling & upscale AI, draf tiktok_direct, omnimux doctor, dan stdio MCP lokal.',
    badge: 'Agent-First CLI v0.9 / agents.md',
    h1: 'Satu pintu terminal untuk riset, studio AI, dan kirim ke TikTok',
    subtitle:
      'Dirancang untuk Claude Code, Codex, Cursor, dan WorkBuddy dengan split-flow auth, diagnostik doctor, dan 20 skills bertingkat.',
    steps: CLI_STEPS,
    hubTitle: 'omnimux',
    hubSub: 'npm install / doctor check',
    flowCaps: [
      {
        title: 'Riset & ekstrak MP4',
        body: 'Metrik 7 platform & ekstrak MP4 8 platform',
      },
      {
        title: 'Influencer & upscale HD',
        body: 'Desain, styling, video inspect, dan upscale HD',
      },
      {
        title: 'Draf langsung & Inspiration',
        body: 'Kuota tiktok_direct & katalog Inspiration',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: 'Contoh perintah nyata',
    tryHeading: 'Perintah langsung sesuai validasi kontrak CLI',
    tryBody:
      'Pilih skenario untuk melihat perintah CLI nyata dan contoh --request-id minimal 8 karakter.',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
  skills: {
    ...SHELL,
    trackBridge: {
      label: 'Tiga jalur terpadu',
      links: [
        {
          kind: 'mcp' as const,
          title: 'Protokol MCP (14 / 18 alat)',
          summary:
            'Pakai Streamable HTTP OAuth 2.1 tanpa instalasi atau bridge stdio lokal 18 alat.',
        },
        {
          kind: 'cli' as const,
          title: 'CLI & Diagnostik (@omnimux/cli)',
          summary:
            'Jalankan alur kerja media berbasis skrip, otorisasi perangkat, dan omnimux doctor.',
        },
      ],
    },
    path: AGENT_PATHS.id.skills,
    title: 'OmniMux Skills | 9 Core & 11 Paket Library',
    description:
      'Pasang @omnimux/cli dan sinkronkan 9 Core plus 11 Library skills ke Claude Code, Codex, dan WorkBuddy dengan diagnostik doctor.',
    badge: '20 Flat Skills / Multi-Host Sync',
    h1: 'Skills resmi datar yang langsung tersinkron ke agent lokal',
    subtitle:
      '9 Core skills terpasang default menjaga prompt tetap ringan, lengkap dengan deteksi dangling_link dan stdio MCP lokal.',
    steps: [SKILL_STEP, CLI_STEPS[1], CLI_STEPS[2]],
    hubTitle: 'OmniMux Skills',
    hubSub: '9 Core / 11 Library',
    flowCaps: [
      {
        title: 'Sinkron per host',
        body: 'Mendukung --target claude/codex/workbuddy dan --dir',
      },
      {
        title: 'Core 9 + Library 11',
        body: 'Perluas selektif kapan saja memakai --only',
      },
      {
        title: 'Panduan agents.md',
        body: 'Kirim /agents.md ke agent untuk konfigurasi mandiri',
      },
    ],
    cards: [...CORE_CARDS, ...SKILL_EXTRA_CARDS],
    tryTitle: 'Contoh pemakaian skill',
    tryHeading: 'Kirim tautan atau brief agar agent memilih skill tepat',
    tryBody:
      'Ubah skenario untuk memeriksa aksi CLI di balik layar; operasi tulis mendukung --dry-run.',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
}
