# DDL cross-check (plan 4K1): iOS Photos.sqlite

The vendor publishes no definition of the photo library. The snapshots of this directory hold only the tables and columns
that `ios.photos` reads and a few it reports as unmapped, with the declared types that published descriptions of real stores
give: descriptions made from an iOS 12.5.7 store and from public reference backups of iOS 13.3.1, 13.4.1, 15.3.1, 16.1.2 and
17.3. The names and types were compared across those descriptions while the plan was written; no script checks them, and no
store was opened here. No description of an iOS 14 or iOS 18 store from a device was found. The order of the columns is not that of a real
store: the parser reads them by name.

| Snapshot | Asset table | Differs by |
|---|---|---|
| `photos-12.sql` | `ZGENERICASSET` | no `ZEXTENDEDATTRIBUTES`, no `ZINFERREDTIMEZONEOFFSET` |
| `photos-13.sql` | `ZGENERICASSET` | both columns; the entity `Asset` is a child of `GenericAsset` |
| `photos-15.sql` | `ZASSET` | `ZIMPORTEDBYBUNDLEIDENTIFIER` and `ZIMPORTEDBYDISPLAYNAME` in place of `ZCREATORBUNDLEID` |
| `photos-17.sql` | `ZASSET` | `ZTRASHEDREASON`, last |

What two independent descriptions agree on: the place of the store; dates as seconds since 2001 in UTC; `ZKIND` 0 photo and 1
video; `ZKINDSUBTYPE` 1, 2, 10, 101, 102 and 103; `ZTRASHEDSTATE` 1 for Recently Deleted; -180, -180 for no position; the join
of the attributes in both directions. What rests on one description or on none, or is in conflict, stays a number in `raw`:
`ZKINDSUBTYPE` 100, `ZSAVEDASSETTYPE`, `ZCLOUDLOCALSTATE`, `ZVISIBILITYSTATE`, `ZTRASHEDREASON`, `ZIMPORTEDBY`.
