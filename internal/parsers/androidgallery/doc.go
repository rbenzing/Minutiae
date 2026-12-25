// Package androidgallery is the android.gallery parser: the photos and videos of the Android media provider (external.db,
// table files) as media records (plan 4K1).
//
// The provider indexes every file of the shared storage. A row is a photo or video when its media_type or its MIME type says
// so; a photo the provider hides (a folder with .nomedia, a hidden name) has media_type 0 and is a record with hidden set. Other
// rows are counted in the note not_media.
//
// What the columns do not say is not said for them. No stored position is raw.location_state "not-indexed": Android 10 to 15 leave
// positions out, so it says nothing about the photo. datetaken may rest on a time zone the provider guessed. date_added is when the
// row was made. date_expires is a planned date and no time of the record.
//
// A trashed photo is deleted (files.is_trashed). After an upgrade to Android 11 the old provider's database stays on the device:
// beside the store of its successor, of the same source and Android user, its rows are stale copies and never live.
//
// A photo is linked to a file of the case only when exactly one of the database's own source is at its path.
package androidgallery
