# Media provider DDL cross-check (plan 4K1)

The Android `external.db` snapshots of this directory. Their statements were extracted by script from the public AOSP
source, never typed. The fetched files were held in scratch only and are not in the repository; each is pinned here by
commit (the peeled tag, `git ls-remote <repo> refs/tags/<tag>^{}`) and SHA-256. Sources are untrusted text: they were read
with regular expressions and never run.

Repository `platform/packages/providers/MediaProvider`, directory `src/com/android/providers/media/`:

| Snapshot | Tag | Commit | File | SHA-256 |
|---|---|---|---|---|
| `900.sql` | android-9.0.0_r1 | `f39c3f11b96c738d338f6d5b4ec872e6d77dedbc` | `MediaProvider.java` | `577d31739d1a64b4ca8378e42c3ed1d4f97bb9010bcb88c827da2cd8d5a8936a` |
| `1023.sql` | android-10.0.0_r1 | `65b2a36e77376d2b1d0d8bbf4aeddbf7a71df50f` | `MediaProvider.java` | `ded067640ff8f970a72dad795497a58cfc26da444057297db08ba132fad3a9cb` |
| `1307.sql` | android-13.0.0_r1 | `a888245da3f04e6ee806730ad0551147f20a9eea` | `DatabaseHelper.java` | `87297815b0dc27a7230a6af6b4fb1bd5832371f81b03aee2130b905c150deb71` |
| `1506.sql` | android-16.0.0_r1 | `d3bb9ac8e6daab448635eaa30e85e2e8d8cbad8e` | `DatabaseHelper.java` | `30a8dbee47a14b170aa892ecd2fc6cecc084fa78ba666b26d1ac1af96df513dd` |

`1023-upgraded-1307.sql` is the 1023 statement followed by the upgrade steps of the android-13.0.0_r1 file, in the order
the source runs them. Replayed in SQLite, it gives the same 96 columns in the same order as `1307.sql`: two parts of the
source that were extracted separately agree.

Limits. The default of `_user_id` is the provider's user in the source and 0 here. Views, triggers, indexes and the
thumbnail, audio and grant tables are left out. The columns a device maker adds are in no public source.
