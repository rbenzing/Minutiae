-- Android media provider, external.db: a version-1023 database upgraded in place to 1307; the CREATE TABLE text is that of 1023.sql.
-- Source: AOSP platform/packages/providers/MediaProvider, src/com/android/providers/media/DatabaseHelper.java, sha256 87297815b0dc27a7230a6af6b4fb1bd5832371f81b03aee2130b905c150deb71, line 1977 to 2075 (the order of the steps).
-- tag android-13.0.0_r1
-- verdict historical
-- user_version 1307
-- Extracted from the source text by script. The default of _user_id is the user of the provider (UserHandle.myUserId()): 0 here.
-- Not in this snapshot: views, triggers, indexes and the thumbnail, audio and grant tables (the parser reads files only).
CREATE TABLE files (_id INTEGER PRIMARY KEY AUTOINCREMENT,_data TEXT UNIQUE COLLATE NOCASE,_size INTEGER,format INTEGER,parent INTEGER,date_added INTEGER,date_modified INTEGER,mime_type TEXT,title TEXT,description TEXT,_display_name TEXT,picasa_id TEXT,orientation INTEGER,latitude DOUBLE,longitude DOUBLE,datetaken INTEGER,mini_thumb_magic INTEGER,bucket_id TEXT,bucket_display_name TEXT,isprivate INTEGER,title_key TEXT,artist_id INTEGER,album_id INTEGER,composer TEXT,track INTEGER,year INTEGER CHECK(year!=0),is_ringtone INTEGER,is_music INTEGER,is_alarm INTEGER,is_notification INTEGER,is_podcast INTEGER,album_artist TEXT,duration INTEGER,bookmark INTEGER,artist TEXT,album TEXT,resolution TEXT,tags TEXT,category TEXT,language TEXT,mini_thumb_data TEXT,name TEXT,media_type INTEGER,old_id INTEGER,is_drm INTEGER,width INTEGER, height INTEGER, title_resource_uri TEXT,owner_package_name TEXT DEFAULT NULL,color_standard INTEGER, color_transfer INTEGER, color_range INTEGER,_hash BLOB DEFAULT NULL, is_pending INTEGER DEFAULT 0,is_download INTEGER DEFAULT 0, download_uri TEXT DEFAULT NULL,referer_uri TEXT DEFAULT NULL, is_audiobook INTEGER DEFAULT 0,date_expires INTEGER DEFAULT NULL,is_trashed INTEGER DEFAULT 0,group_id INTEGER DEFAULT NULL,primary_directory TEXT DEFAULT NULL,secondary_directory TEXT DEFAULT NULL,document_id TEXT DEFAULT NULL,instance_id TEXT DEFAULT NULL,original_document_id TEXT DEFAULT NULL,relative_path TEXT DEFAULT NULL,volume_name TEXT DEFAULT NULL);
CREATE TABLE log (time DATETIME, message TEXT);
-- @phase 1
ALTER TABLE files ADD COLUMN artist_key TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN album_key TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN genre TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN genre_key TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN genre_id INTEGER;
ALTER TABLE files ADD COLUMN author TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN bitrate INTEGER DEFAULT NULL;
ALTER TABLE files ADD COLUMN capture_framerate REAL DEFAULT NULL;
ALTER TABLE files ADD COLUMN cd_track_number TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN compilation INTEGER DEFAULT NULL;
ALTER TABLE files ADD COLUMN disc_number TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN is_favorite INTEGER DEFAULT 0;
ALTER TABLE files ADD COLUMN num_tracks INTEGER DEFAULT NULL;
ALTER TABLE files ADD COLUMN writer TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN exposure_time TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN f_number TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN iso INTEGER DEFAULT NULL;
ALTER TABLE files ADD COLUMN scene_capture_type INTEGER DEFAULT NULL;
ALTER TABLE files ADD COLUMN generation_added INTEGER DEFAULT 0;
ALTER TABLE files ADD COLUMN generation_modified INTEGER DEFAULT 0;
ALTER TABLE files ADD COLUMN xmp BLOB DEFAULT NULL;
ALTER TABLE files ADD COLUMN _transcode_status INTEGER DEFAULT 0;
ALTER TABLE files ADD COLUMN _video_codec_type TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN _modifier INTEGER DEFAULT 0;
ALTER TABLE files ADD COLUMN is_recording INTEGER DEFAULT 0;
ALTER TABLE files ADD COLUMN redacted_uri_id TEXT DEFAULT NULL;
ALTER TABLE files ADD COLUMN _user_id INTEGER DEFAULT 0;
CREATE TABLE deleted_media (_id INTEGER PRIMARY KEY AUTOINCREMENT,old_id INTEGER UNIQUE, generation_modified INTEGER NOT NULL);
ALTER TABLE files ADD COLUMN _special_format INTEGER DEFAULT NULL;
