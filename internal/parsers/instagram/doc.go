// Package instagram holds two parsers of the direct messages Instagram keeps on a phone: android.instagram reads
// databases/direct.db, whose messages and conversations are JSON texts, and ios.instagram reads
// DirectSQLiteDatabase/<account id>.db, whose messages and conversations are NSKeyedArchiver archives. Both decode a row
// to the same item, which package chat turns into a message, a call or people.
//
// The app keeps the last messages of each conversation only, so a conversation in the database is rarely complete. An
// item of a type that was not seen in real data is kept with its type and the statement that its content was not read.
package instagram
