-- primary.docobjects of Snapchat, as sqlite_master states it in a public iOS 17 reference image.
CREATE TABLE snapchatter (rowid INTEGER PRIMARY KEY AUTOINCREMENT, p BLOB, userId STRING, UNIQUE (userId));
pragma user_version = 0;
