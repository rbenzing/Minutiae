-- DirectSQLiteDatabase/<account id>.db of Instagram for iOS, as sqlite_master states it in public iOS 15 and iOS 17
-- reference images. The app puts another number in user_version with every version of its own.
CREATE TABLE threads (
thread_id TEXT UNIQUE NOT NULL,
thread_id_v2 TEXT,
viewer_id TEXT NOT NULL,
metadata BLOB,
thread_messages_range BLOB,
visual_message_info BLOB,
row_id INTEGER PRIMARY KEY AUTOINCREMENT
);
CREATE TABLE mutations (
mutation_id TEXT UNIQUE NOT NULL,
archive BLOB NOT NULL,
row_id INTEGER PRIMARY KEY AUTOINCREMENT
);
CREATE TABLE messages (
message_id TEXT NOT NULL,
thread_id TEXT NOT NULL,
archive BLOB NOT NULL,
class_name TEXT NOT NULL,
row_id INTEGER PRIMARY KEY AUTOINCREMENT
);
PRAGMA user_version = 1702410265;
