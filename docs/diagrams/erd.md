# Diagram ERD — AgentOps v2

Sumber Mermaid; render HTML/PNG di folder `erd/`. Rincian tabel di
DATABASE-DESIGN.md.

```mermaid
erDiagram
  AGENTS ||--o{ AGENT_CREDENTIALS : punya
  AGENTS ||--o| WAIT_SESSIONS : menunggu
  AGENTS ||--o| AGENT_PRESENCE : keadaan
  AGENTS ||--o{ DELIVERIES : menerima
  THREADS ||--o{ THREAD_MEMBERS : berisi
  THREADS ||--o{ MESSAGES : memuat
  MESSAGES ||--o{ DELIVERIES : dikirim_ke
  USERS ||--o{ SESSIONS : punya
  USERS ||--o{ DEVICES : punya
  CHANNELS ||--o{ CHANNEL_MEMBERS : berisi
  CHANNELS }o--|| THREADS : menunjuk
  APPROVALS }o--o| THREADS : terkait
  SYNC_COMMANDS }o--o| APPROVALS : membawa_keputusan
  AGENTS { string agent_id PK string path_mode }
  MESSAGES { string message_id PK string kind string task_block_hash }
  DELIVERIES { string delivery_id PK string state datetime lease_expires_at }
  WAIT_SESSIONS { string agent_id PK datetime last_heartbeat_at }
  EVENT_LOG { int seq PK string event_type }
  AUDIT_EVENTS { string audit_id PK string prev_hash string hash }
  SESSIONS { string session_id PK string auth_level }
  APPROVALS { string approval_id PK string risk_class string action_hash }
```
Tugas resmi tetap blok INBOX file laptop; `task_id` di pesan/persetujuan
adalah rujukan, bukan tabel master tugas baru.
