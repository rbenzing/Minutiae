-- Android media provider, external.db: the tables a new database has at the tag.
-- Source: AOSP platform/packages/providers/MediaProvider, src/com/android/providers/media/MediaProvider.java, sha256 577d31739d1a64b4ca8378e42c3ed1d4f97bb9010bcb88c827da2cd8d5a8936a, line 812, 825.
-- tag android-9.0.0_r1
-- verdict verified
-- user_version 900
-- Extracted from the source text by script. The default of _user_id is the user of the provider (UserHandle.myUserId()): 0 here.
-- Not in this snapshot: views, triggers, indexes and the thumbnail, audio and grant tables (the parser reads files only).
CREATE TABLE files (_id INTEGER PRIMARY KEY AUTOINCREMENT,_data TEXT UNIQUE COLLATE NOCASE,_size INTEGER,format INTEGER,parent INTEGER,date_added INTEGER,date_modified INTEGER,mime_type TEXT,title TEXT,description TEXT,_display_name TEXT,picasa_id TEXT,orientation INTEGER,latitude DOUBLE,longitude DOUBLE,datetaken INTEGER,mini_thumb_magic INTEGER,bucket_id TEXT,bucket_display_name TEXT,isprivate INTEGER,title_key TEXT,artist_id INTEGER,album_id INTEGER,composer TEXT,track INTEGER,year INTEGER CHECK(year!=0),is_ringtone INTEGER,is_music INTEGER,is_alarm INTEGER,is_notification INTEGER,is_podcast INTEGER,album_artist TEXT,duration INTEGER,bookmark INTEGER,artist TEXT,album TEXT,resolution TEXT,tags TEXT,category TEXT,language TEXT,mini_thumb_data TEXT,name TEXT,media_type INTEGER,old_id INTEGER,is_drm INTEGER,width INTEGER, height INTEGER, title_resource_uri TEXT);
CREATE TABLE log (time DATETIME, message TEXT);
