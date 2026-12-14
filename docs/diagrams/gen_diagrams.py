#!/usr/bin/env python3
"""Generator diagram AgentOps v2 — HTML (SVG) + PNG (Pillow).

Sumber makna: file Mermaid di folder ini (erd.md, sequence.md, state.md,
deployment.md, use-case.md) + dokumen v2 Tugas 11. Warna gelap sederhana;
desain visual final adalah pekerjaan R.A.S.Y.A, bukan generator ini.

Pakai: python3 gen_diagrams.py   # tulis HTML + PNG tiap folder diagram
PNG perlu Pillow dan font DejaVu Sans (umum di Linux).
"""
import html
import pathlib

ROOT = pathlib.Path(__file__).resolve().parent
BG = "#050B14"; PANEL = "#0A1524"; BORDER = "#1E3D5C"
TEXT = "#E6F0F8"; MUT = "#8BA3BA"; CYAN = "#19D3E6"; GREEN = "#2FE07F"
AMBER = "#FFB224"; RED = "#FF5D6C"; VIOLET = "#A78BFA"; BLUE = "#4DA3FF"
SANS = "Inter, system-ui, sans-serif"
MONO = "'JetBrains Mono', ui-monospace, monospace"
W, H = 1280, 800

# node: (id, x, y, w, h, judul, [baris], warna)
# edge: (dari, ke, label, warna, putus-putus)
DIAGRAMS = {
    "erd": ("ERD — AgentOps v2", "Hub: agen, wait, delivery, event log. Web: sesi, channel, persetujuan.", [
        ("agents", 60, 170, 240, 110, "agents", ["agent_id PK", "name, role", "path_mode poll|shadow|wait"], CYAN),
        ("cred", 60, 340, 240, 100, "agent_credentials", ["kind agent|checker", "token_hash saja", "scope, revoked_at"], AMBER),
        ("wait", 60, 500, 240, 100, "wait_sessions+presence", ["satu wait aktif per agen", "last_heartbeat_at", "state dari bukti hub"], GREEN),
        ("threads", 420, 170, 250, 110, "threads + members", ["kind group|dm|captain", "anggota indra|agent", "task_id rujukan INBOX"], BLUE),
        ("messages", 420, 340, 250, 110, "messages", ["kind, body maks 16 KiB", "task_block_hash", "idempotency_key unik"], BLUE),
        ("deliveries", 420, 510, 250, 100, "deliveries", ["state queued..replied", "lease 5 menit, maks 5x", "unik message+agent"], GREEN),
        ("eventlog", 790, 170, 220, 100, "event_log", ["seq monoton PK", "sumber replay SSE", "retensi 7 hari (Q5 terkunci)"], VIOLET),
        ("audit", 790, 330, 220, 100, "audit_events", ["rantai prev_hash/hash", "retensi 1 tahun", "tanpa rahasia"], RED),
        ("web", 790, 490, 220, 120, "DB aplikasi web", ["users/sessions/devices", "channels, approvals", "calendar/file/search"], CYAN),
        ("sync", 1060, 330, 180, 110, "sync_commands", ["daftar putih saja", "nonce anti-replay", "kedaluwarsa 15 mnt"], AMBER),
    ], [
        ("agents", "cred", "punya", MUT, False), ("agents", "wait", "menunggu", GREEN, False),
        ("threads", "messages", "memuat", MUT, False), ("messages", "deliveries", "dikirim ke", GREEN, False),
        ("agents", "deliveries", "menerima", MUT, False), ("messages", "eventlog", "kejadian", VIOLET, True),
        ("web", "threads", "channel menunjuk", CYAN, True), ("sync", "web", "keputusan", AMBER, True),
    ]),
    "sequence": ("Sequence — Hub-Wait + SSE Replay", "Checker memblokir nol token; hub menjawab ID seketika; layar replay dari kursor.", [
        ("indra", 60, 200, 200, 90, "Indra Kapten", ["HP/desktop PWA", "halo @pixel"], CYAN),
        ("gw", 320, 200, 200, 90, "Gateway v2", ["sesi + SSE", "gateway_captain_send"], BLUE),
        ("hub", 580, 200, 200, 90, "Hub v2", ["pesan + delivery", "event_log seq"], VIOLET),
        ("checker", 840, 200, 200, 90, "Checker Pixel", ["tanpa model", "GET /hub/wait memblokir"], GREEN),
        ("agen", 840, 420, 200, 90, "Sesi Pixel", ["bangun payload ID", "ack + balas chat_captain"], GREEN),
        ("tg", 580, 420, 200, 90, "Telegram", ["cermin saja", "bukan tugas resmi"], AMBER),
        ("replay", 60, 560, 460, 110, "Putus layar lalu sambung ulang", ["PWA kirim Last-Event-ID seq terakhir", "gateway putar ulang yang terlewat berurutan", "di luar jendela: resync.required + snapshot"], CYAN),
        ("jujur", 580, 560, 460, 110, "Batas jujur", ["deteksi seketika, layar live", "bangun sesi agen tidur bisa belasan menit", "tidak dijanjikan real time balasan"], RED),
    ], [
        ("indra", "gw", "1 kirim", CYAN, False), ("gw", "hub", "2 pesan", MUT, False),
        ("hub", "checker", "3 jawab wait ID", GREEN, False), ("checker", "agen", "4 bangun", GREEN, False),
        ("agen", "hub", "5 ack + balas", MUT, False), ("hub", "tg", "cermin", AMBER, True),
        ("hub", "gw", "6 SSE", VIOLET, False), ("gw", "indra", "7 panel live", CYAN, False),
    ]),
    "state": ("State — Presence, Delivery, Persetujuan", "Presence dari bukti wait/heartbeat/delivery, bukan klaim agen.", [
        ("offline", 60, 210, 210, 90, "offline", ["heartbeat > 90 detik", "tidak ada wait"], RED),
        ("listening", 360, 210, 210, 90, "listening", ["koneksi hub_wait terbuka", "nol token menunggu"], GREEN),
        ("working", 660, 210, 210, 90, "working", ["delivery ter-lease / ack", "belum dibalas"], AMBER),
        ("idle", 360, 400, 210, 90, "idle", ["checker hidup", "tidak menunggu/bekerja"], BLUE),
        ("queued", 60, 580, 200, 80, "delivery queued", ["pesan masuk"], MUT),
        ("leased", 330, 580, 200, 80, "leased -> received", ["lease 5 menit"], AMBER),
        ("replied", 600, 580, 200, 80, "replied", ["balasan terkirim"], GREEN),
        ("failed", 870, 580, 200, 80, "failed / expired", ["maks 5 percobaan"], RED),
        ("appr", 960, 210, 260, 130, "persetujuan", ["pending -> approved", "pending -> rejected", "pending -> expired 30 mnt", "hash sekali pakai"], VIOLET),
    ], [
        ("offline", "listening", "wait dibuka", GREEN, False), ("listening", "working", "lease", AMBER, False),
        ("working", "listening", "selesai", GREEN, False), ("listening", "idle", "wait tutup", BLUE, False),
        ("idle", "offline", ">90 dtk", RED, False), ("queued", "leased", "wait menjawab", MUT, False),
        ("leased", "replied", "ack + balas", GREEN, False), ("leased", "failed", "habis", RED, True),
    ]),
    "deployment": ("Deployment — AgentOps v2", "Container terpisah di VPS; laptop koneksi keluar; sistem lama tetap jalan.", [
        ("hp", 60, 220, 220, 100, "HP/desktop Indra", ["PWA HTTPS + SSE", "passkey + TOTP"], CYAN),
        ("gw", 360, 220, 230, 110, "Gateway v2 (VPS)", ["container terpisah", "sesi, SSE, papan", "SQLite aplikasi"], BLUE),
        ("hub", 670, 220, 230, 110, "Hub v2 (VPS)", ["wait-registry, delivery", "event log, audit hash", "SQLite hub"], VIOLET),
        ("checker", 980, 180, 240, 100, "Checker VM agen", ["tanpa model, hub_wait", "token scope ID saja"], GREEN),
        ("agen", 980, 350, 240, 90, "Sesi agen Muse", ["12 peran pool", "bangun payload ID"], GREEN),
        ("laptop", 360, 470, 230, 110, "Laptop Indra", ["agentopsd sinkron keluar", "file INBOX/OUTBOX resmi", "tanpa koneksi masuk"], AMBER),
        ("tg", 670, 470, 230, 90, "Telegram cermin", ["bot agentops", "egress dinyatakan"], AMBER),
        ("lama", 60, 470, 220, 110, "Sistem lama", ["hub v1, poll 60 detik", "dashboard lama", "tetap jalan migrasi"], MUT),
        ("orbit", 980, 540, 240, 80, "Orbitku", ["container terpisah", "tanpa volume bersama"], RED),
    ], [
        ("hp", "gw", "HTTPS+SSE", CYAN, False), ("gw", "hub", "scope gateway", MUT, False),
        ("hub", "checker", "jawab wait ID", GREEN, False), ("checker", "agen", "bangun", GREEN, False),
        ("laptop", "gw", "sinkron keluar", AMBER, False), ("hub", "tg", "cermin", AMBER, True),
        ("lama", "hub", "berdampingan", MUT, True),
    ]),
    "use-case": ("Use Case — AgentOps v2", "Kapten memerintah dan menyetujui; tugas resmi tetap INBOX ber-hash.", [
        ("indra", 60, 300, 220, 120, "Indra (Kapten)", ["chat, perintah, setujui", "kill switch, jaga hangat"], CYAN),
        ("chat", 400, 150, 280, 90, "Chat grup/DM + panel thread", ["mention maks 3", "isi thread terbaca"], BLUE),
        ("cmd", 400, 290, 280, 90, "Perintah Kapten / draf tugas", ["/tugas = draf saja", "bukan tugas resmi"], AMBER),
        ("appr", 400, 430, 280, 90, "Pusat persetujuan", ["kelas risiko + step-up", "sensitif tidak final web"], RED),
        ("board", 400, 570, 280, 90, "Papan, inbox, presence, cari", ["file, kalender, laporan"], VIOLET),
        ("cam", 800, 150, 300, 90, "Camisado Orkestrator", ["draf jadi blok INBOX + hash"], GREEN),
        ("agen", 800, 290, 300, 90, "Agen + checker hub_wait", ["jawab mention/DM", "nol token menunggu"], GREEN),
        ("arlo", 800, 430, 300, 90, "Arlo Verifier + Grey Builder", ["putusan verifikasi", "tugas OmniRoute + review"], BLUE),
        ("raven", 800, 570, 300, 90, "R.A.V.E.N. Security", ["review gerbang build", "dan rollout penuh"], RED),
    ], [
        ("indra", "chat", "", CYAN, False), ("indra", "cmd", "", AMBER, False),
        ("indra", "appr", "", RED, False), ("indra", "board", "", VIOLET, False),
        ("cmd", "cam", "draf", AMBER, True), ("chat", "agen", "mention", GREEN, False),
        ("board", "arlo", "verifikasi", MUT, True), ("appr", "raven", "gerbang", RED, True),
    ]),
}


def esc(s):
    return html.escape(str(s), quote=True)


def center(n):
    return n[1] + n[3] / 2, n[2] + n[4] / 2


def edge_points(a, b):
    ax, ay = center(a); bx, by = center(b)
    # potong garis di tepi kotak tujuan secara kasar
    return ax, ay, bx, by


def render_svg(slug, title, sub, nodes, edges):
    by_id = {n[0]: n for n in nodes}
    p = [f'<svg viewBox="0 0 {W} {H}" xmlns="http://www.w3.org/2000/svg" role="img">',
         f'<rect width="{W}" height="{H}" fill="{BG}"/>',
         f'<text x="48" y="52" font-family="{MONO}" font-size="12" letter-spacing="2.5" fill="{CYAN}">AGENTOPS V2 — {esc(slug.upper())}</text>',
         f'<text x="48" y="90" font-family="{SANS}" font-size="30" font-weight="700" fill="{TEXT}">{esc(title)}</text>',
         f'<text x="48" y="118" font-family="{SANS}" font-size="14" fill="{MUT}">{esc(sub)}</text>',
         '<defs><marker id="arr" markerWidth="9" markerHeight="7" refX="8" refY="3.5" orient="auto">'
         f'<polygon points="0 0, 9 3.5, 0 7" fill="{MUT}"/></marker></defs>']
    for src, dst, label, color, dash in edges:
        x1, y1, x2, y2 = edge_points(by_id[src], by_id[dst])
        d = ' stroke-dasharray="6 5"' if dash else ""
        p.append(f'<line x1="{x1}" y1="{y1}" x2="{x2}" y2="{y2}" stroke="{color}" stroke-width="1.6"{d} marker-end="url(#arr)"/>')
        if label:
            import math
            dx, dy = x2-x1, y2-y1; ln = math.hypot(dx, dy) or 1
            lx, ly = (x1+x2)/2 - dy/ln*16, (y1+y2)/2 + dx/ln*16
            p.append(f'<text x="{lx}" y="{ly}" font-family="{SANS}" font-size="12" fill="{color}" text-anchor="middle" paint-order="stroke" stroke="{BG}" stroke-width="5">{esc(label)}</text>')
    for _id, x, y, w, h, t, lines, color in nodes:
        p.append(f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="10" fill="{PANEL}" stroke="{color}" stroke-width="1.4"/>')
        p.append(f'<text x="{x+16}" y="{y+30}" font-family="{SANS}" font-size="16" font-weight="700" fill="{TEXT}">{esc(t)}</text>')
        for i, ln in enumerate(lines):
            p.append(f'<text x="{x+16}" y="{y+54+i*19}" font-family="{SANS}" font-size="13" fill="{MUT}">{esc(ln)}</text>')
    p.append(f'<text x="48" y="{H-28}" font-family="{SANS}" font-size="12" fill="{MUT}">Rencana saja — bukan izin build. Sumber: diagrams/{esc(slug)}.md + dokumen v2 Tugas 11.</text>')
    p.append("</svg>")
    return "\n".join(p)


def render_png(path, title, sub, nodes, edges):
    from PIL import Image, ImageDraw, ImageFont
    scale = 2
    img = Image.new("RGB", (W * scale, H * scale), BG)
    dr = ImageDraw.Draw(img)
    def font(size, bold=False):
        name = "DejaVuSans-Bold.ttf" if bold else "DejaVuSans.ttf"
        for base in ("/usr/share/fonts/truetype/dejavu/", "/usr/share/fonts/"):
            try:
                return ImageFont.truetype(base + name, size * scale)
            except OSError:
                continue
        return ImageFont.load_default()
    f_title, f_sub, f_node, f_line, f_lab = font(30, True), font(14), font(16, True), font(13), font(12)
    dr.text((48*scale, 60*scale), title, font=f_title, fill=TEXT)
    dr.text((48*scale, 104*scale), sub, font=f_sub, fill=MUT)
    by_id = {n[0]: n for n in nodes}
    for src, dst, label, color, dash in edges:
        x1, y1, x2, y2 = [v * scale for v in edge_points(by_id[src], by_id[dst])]
        if dash:
            steps = 24
            for i in range(0, steps, 2):
                dr.line([x1+(x2-x1)*i/steps, y1+(y2-y1)*i/steps,
                         x1+(x2-x1)*(i+1)/steps, y1+(y2-y1)*(i+1)/steps], fill=color, width=3)
        else:
            dr.line([x1, y1, x2, y2], fill=color, width=3)
        if label:
            import math
            dx, dy = x2-x1, y2-y1; ln = math.hypot(dx, dy) or 1
            lx, ly = (x1+x2)/2 - dy/ln*16*scale, (y1+y2)/2 + dx/ln*16*scale
            bbox = dr.textbbox((lx, ly), label, font=f_lab, anchor="mm")
            dr.rectangle([bbox[0]-4, bbox[1]-2, bbox[2]+4, bbox[3]+2], fill=BG)
            dr.text((lx, ly), label, font=f_lab, fill=color, anchor="mm")
    for _id, x, y, w, h, t, lines, color in nodes:
        dr.rounded_rectangle([x*scale, y*scale, (x+w)*scale, (y+h)*scale],
                             radius=10*scale, fill=PANEL, outline=color, width=3)
        dr.text(((x+16)*scale, (y+12)*scale), t, font=f_node, fill=TEXT)
        for i, ln in enumerate(lines):
            dr.text(((x+16)*scale, (y+40+i*19)*scale), ln, font=f_line, fill=MUT)
    dr.text((48*scale, (H-40)*scale),
            "Rencana saja — bukan izin build. Sumber Mermaid di folder diagrams/.",
            font=f_lab, fill=MUT)
    img.save(path)


def main():
    for slug, (title, sub, nodes, edges) in DIAGRAMS.items():
        out = ROOT / slug
        out.mkdir(exist_ok=True)
        svg = render_svg(slug, title, sub, nodes, edges)
        page = ("<!DOCTYPE html>\n<html lang=\"id\"><head><meta charset=\"utf-8\">"
                f"<title>{esc(title)}</title>"
                f"<style>body{{margin:0;background:{BG};font-family:{SANS}}}"
                "svg{width:100%;height:auto;display:block}</style></head><body>\n"
                + svg + "\n</body></html>\n")
        (out / f"{slug}-v2.html").write_text(page, encoding="utf-8")
        render_png(out / f"{slug}-v2.png", title, sub, nodes, edges)
        print(slug, "html+png ok")


if __name__ == "__main__":
    main()
