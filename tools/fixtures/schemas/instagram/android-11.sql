-- direct.db of Instagram for Android, user_version 11, as sqlite_master states it in a public Android 14 reference image.
CREATE TABLE android_metadata (locale TEXT);
CREATE TABLE threads(_id integer primary key autoincrement, user_id text, thread_id text, recipient_ids text, last_activity_time integer, is_permitted integer, thread_info text not null);
CREATE TABLE messages(_id integer primary key autoincrement, user_id text, server_item_id text, client_item_id text, thread_id text, recipient_ids text, timestamp integer not null, message_type text not null, text text, message text not null);
CREATE INDEX threadId ON messages (thread_id);
CREATE TABLE session(user_id TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE mutations(_id integer primary key autoincrement, user_id text, mutation_type text not null, mutation text not null);
CREATE TABLE db_created_config(user_id TEXT PRIMARY KEY, value TEXT NOT NULL);
PRAGMA user_version = 11;
