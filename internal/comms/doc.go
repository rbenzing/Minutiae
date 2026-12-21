// Package comms summarizes the communications of a case (plan 6B): for every address its messages and calls name, how
// many there are, through which apps, when, under which names, and how many of them are not live; and the links between
// addresses that share a conversation. It reads the case through records.Reader and the record-type packages, writes
// nothing, and computes the summary on each call.
//
// An address is the exact byte string a payload stores: two spellings of one number, or one person's number in two apps,
// are two addresses. Nothing is merged, normalized or inferred, and the device owner is not detected: an address that is
// the owner's is shown like any other.
package comms
