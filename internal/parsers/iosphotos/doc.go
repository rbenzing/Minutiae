// Package iosphotos is the ios.photos parser: the photos and videos of the iOS photo library (Photos.sqlite, table ZASSET from
// iOS 14 and ZGENERICASSET before) as media records (plan 4K1).
//
// The table is chosen by which exists, never by a version. The names of the columns and the meaning of their codes come from
// published descriptions of real stores: the vendor publishes none. A code whose sources disagree is kept as a number in raw.
//
// What the library says of an asset is not always what it seems. ZDATECREATED is the date the library shows; the user can change
// it, and for a received picture it can be the time it was saved. A position of -180, -180 is how the library writes "none"
// (raw.location_state "none-recorded"). An asset in Recently Deleted is a row like any other, with ZTRASHEDSTATE 1: it is deleted
// by its app, not recovered.
//
// The name at import, the size, the time zone and the app that brought the asset are in ZADDITIONALASSETATTRIBUTES. Its row is
// used only when it points back to the asset.
//
// An asset is linked to a file of the case only when exactly one of the library's own source is at its path. No file is normal:
// the original can be in the cloud only.
package iosphotos
