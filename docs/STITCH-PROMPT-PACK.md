# STITCH-PROMPT-PACK — AgentOps v2

- Tanggal: 14 Desember 2026 · R.A.S.Y.A (UI/UX Designer), Tugas 4
- Project Stitch baru: **AgentOps v2** (terpisah dari project lama "AgentOps Fase 8").
- Yang mengikat tetap `DESIGN.md` + `Design-System.md` + `mockup-v2.html`; layar Stitch adalah preview — label/contoh data hasil generate bisa bergeser dari spec.
- Cara pakai: kirim Master (§1) dulu untuk layar design system, lalu P-01 sendiri, lalu P-02–P-04 satu batch, lalu P-05–P-06 satu batch. P-07–P-08 hanya bila Indra minta layar tambahan.

Data contoh yang sama di semua layar: Kapten Indra, pesan "halo @pixel, status spike hub_wait bagaimana?", tugas `AOPS-20261214-001`, thread `thr_v2k4`, jam WIB. Presence contoh: Pixel `listening`, Grey `working`, Arlo `idle`, Zeta `offline`, sisanya campuran jujur. Tidak ada kolom/nilai rahasia di layar mana pun.

## 1. Master prompt — design system

```text
Create a design system screen for "AgentOps v2", a dark operations console for one captain (Indra) supervising 12 AI agents. Deep navy background #050B14, panels #0A1524 / #0D1A2C / #0F2036, borders #17304A, primary cyan #19D3E6, text #E6F0F8, muted #8BA3BA. Success #2FE07F, warning #FFB224, danger #FF5D6C, violet #A78BFA, blue #4DA3FF, pink #FF7AC6. Font Inter for UI, JetBrains Mono for IDs, timestamps and enums. Panel radius 10px, card radius 8px, pill badges, subtle 44px background grid. Show: color tokens, typography scale, presence badges with text labels (Mendengarkan/listening cyan, Bekerja/working green, Idle amber, Offline red), message delivery chips (Antre, Lease, Diterima, Dibalas, Gagal), risk class badges (Baca-saja, Ubah file project, Ubah layanan, Sensitif), buttons, segmented control poll/shadow/wait, agent card, message header "Nama • Peran", and a live-connection indicator "Live · SSE". UI text in Indonesian. Status is never color alone. No secret/token fields anywhere.
```

## 2. Prompt per layar

### P-01 — Chat Kapten grup + panel thread berisi pesan (desktop, layar utama)

```text
Desktop web app screen, dark navy AgentOps v2 design system above. Three columns: left sidebar 238px with channels (#umum Kapten selected, #tugas, #audit) and DM list of 12 agents with presence dots and text labels; center column "Chat Kapten" group chat with message headers "Indra • Kapten" (amber left accent) and "Pixel • Planner", a mention chip @pixel, composer at bottom with placeholder "Perintah Kapten… @agen atau /tugas" and a note "Maks 3 agen per pesan"; below the chat, a clearly visible thread panel titled "Panel thread · thr_v2k4" showing the actual message contents of the selected thread: sender name and role, time in WIB, safe plain text, and per-message delivery status chips Antre/Lease/Diterima/Dibalas, plus a "Muat pesan lama" button. Right column 320px: "12 agen" presence list (listening/working/idle/offline with text labels and last-changed times) and pending approvals summary. Header shows "● Live · SSE" connection indicator. Honest helper text near an idle agent: "Agen tidur bisa belasan menit bangun; deteksi pesan seketika, bangun sesi di luar kendali layar ini." Indonesian UI text. No secret fields.
```

### P-02 — Kartu status 12 agen, presence jujur (desktop)

```text
Desktop screen in the same dark design system: grid of 12 agent cards — Camisado Orkestrator, Pixel Planner, Grey Builder, Arlo Verifier, Astra Researcher, Lyra Infra, Arka Data, R.A.S.Y.A UI/UX, A.L.V.A Finance, O.R.I.O.N Monitor, R.A.V.E.N. Security, Zeta Sandbox. Each card: initial avatar with accent color, name, role, presence badge with Indonesian label plus mono enum (Mendengarkan/listening, Bekerja/working, Idle, Offline), last changed time WIB, queue count, active task, and migration path chip poll/shadow/wait. A listening card says "Checker menunggu di hub_wait · nol token menunggu". An offline card says "Terakhir terlihat 08:57:03 WIB". Legend at top explaining each presence state in plain words. Header "● Live · SSE". Indonesian UI text.
```

### P-03 — Papan tugas (desktop)

```text
Desktop kanban board in the same dark design system, columns: Draf, Di INBOX, Terkirim, Berjalan, Menunggu Arlo, Selesai, Terhambat. Task cards show title, agent name and role, project, mono task ID like AOPS-20261214-001, thread link, and Arlo verification verdict where relevant. One dashed-border card labeled "Draf — menunggu Camisado membuat blok INBOX + hash". Filters on top: agent and project chips. A stale-sync banner: "Data laptop terakhir 09:36 WIB". Indonesian UI text, mono enums small on cards.
```

### P-04 — Pusat persetujuan (desktop)

```text
Desktop approval center in the same dark design system. Queue of approval cards: summary, requester agent, risk class badge (Baca-saja green, Ubah file project blue, Ubah layanan amber, Sensitif red), short mono action hash, countdown "Kedaluwarsa dalam 24:10", impact text. Approve button cyan, reject outlined red with required reason field. The Sensitif card has NO final approve button, instead text "Kelas sensitif tidak final dari web — izin per tindakan dari Indra". One expired card greyed in history section. Step-up passkey sheet hint on the Ubah layanan card. Indonesian UI text.
```

### P-05 — HP: Chat Kapten + panel thread layar penuh

```text
Mobile phone screen, same dark design system, single column. Top bar "Chat Kapten" with "● Live · SSE". Group messages with headers "Indra • Kapten" and "Pixel • Planner", mention chip @pixel, delivery status chips under messages. A full-screen thread panel section titled "Thread thr_v2k4" showing actual message contents with sender, WIB time, text, and status Antre/Lease/Diterima/Dibalas, "Muat pesan lama" button. Composer above bottom navigation. Bottom navigation five items: Chat, Tugas, Setujui with count badge 2, Cari, Lainnya. Touch targets at least 44px. Indonesian UI text.
```

### P-06 — HP: Setujui + lembar agen

```text
Mobile phone screen, same dark design system. Approval list with large approve/reject buttons (at least 44px), risk badges, short hash, expiry countdown; sensitif card without final approve button. Below, an agent presence bottom sheet listing agents with Mendengarkan/Bekerja/Idle/Offline text labels and last-changed times. Bottom navigation: Chat, Tugas, Setujui with badge, Cari, Lainnya. Indonesian UI text.
```

### P-07 — Pengaturan: jaga hangat + sakelar migrasi (opsional)

```text
Desktop settings screen, same dark design system. Section "Migrasi jalur per agen": rows per agent with segmented control poll/shadow/wait, shadow row showing "Deteksi wait 0,4 dtk vs poll 38 dtk — pesan sama, tanpa bangun", rollback note. Section "Jaga hangat": per-agent switch default off, only enabled for active task, meter "Bangun hari ini 12/40" plus period cost. Section "Perangkat & sesi": passkey devices, revoke session. Kill switch with two-step confirmation. No secret fields. Indonesian UI text.
```

### P-08 — Masuk passkey (opsional)

```text
Centered login card on deep navy #050B14 with subtle grid, same design system. Title "AgentOps v2", subtitle "Wadah Kapten 12 agen". Large primary button "Masuk dengan passkey", secondary link "Pakai kode TOTP cadangan", note "Sesi TOTP terbatas: tindakan berisiko butuh passkey". Generic failure message area without revealing the cause. Indonesian UI text.
```

## 3. Follow-up prompt (bila layar bergeser dari spec)

```text
Keep the layout. Fix only these: presence badges must always show Indonesian text label plus mono enum, never color alone; the thread panel must show actual message contents with sender, WIB time and delivery status; remove any secret/token field; the Sensitif approval card must not have a final approve button; keep helper text honest about sleeping agents taking many minutes to wake.
```

## 4. Ketertelusuran

P-01 → V-02 · P-02 → V-04 · P-03 → V-05 · P-04 → V-07 · P-05 → HP-1 · P-06 → HP-2/HP-3 · P-07 → V-12 · P-08 → V-01. Layar V-03, V-06, V-08–V-11 ada di mockup; prompt-nya menyusul pola yang sama bila Indra minta generate penuh.
