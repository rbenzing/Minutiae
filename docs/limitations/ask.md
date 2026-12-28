# Limitations: questions to a language model

What the current build does not do, does approximately, or has not validated, for `internal/ask`, `internal/llm` and the `ask` command. Part of the [known limitations](../limitations.md), which say how to add or close an item.

- An answer is a lead. Minutiae checks that a cited record exists and was read, not that the sentence follows from it. Read the cited records.
- The model can choose a wrong search, for example the wrong direction or period. "Counted by Minutiae" says what was counted: compare it with the question.
- A search that finds nothing says only that these words, this person and this period have no match. The model may have looked for the wrong word.
- The check of numbers compares forms, not meaning: a number that stands in a cited record for something else is not marked, and a right one that the model computed or rounded is. Numbers in words are compared from two to twelve, in English; months by their English names.
- Only the records are searched: no pictures, no sound, no bytes of artifacts, and nothing by meaning. An artifact no parser read is not in an answer, and that is not said.
- Times and days are UTC. A question in local time is not converted. A record whose time has a known offset is shown to the model in both forms, and the local one is always marked as not checked. A local time whose zone is not known is shown as it stands and named so; it counts in a period when it falls inside as if it were UTC, and within 14 hours of the period it is told as left out.
- A name is matched by whole words, an address by its words, a number by its digits: numbers of 7 digits or more are the same when one ends in the other, so that the codes of the country and the area can be missing. Two numbers that share this end are both taken, listed and counted apart. A nickname, another spelling or another form of an accent is not matched; names that contain what was asked for are told when nothing matches.
- What cannot be known is left out and told, not counted: a direction, a time or the people of a record. With a person named, that includes every message and call that does not say who took part, so "nothing was found" for a person is seldom certain in a case with such records.
- "Received from" and "sent to" a person count what names them as sender or recipient. Messages of a group they are only a member of are told as a number of their own.
- A record is shown to the model with 300 characters of its text, one opened alone with 2,000. A cut is marked to the model.
- Every search and count reads all records its types, words, period and state select, and one with a person all messages, calls and contacts once. In a very large case it can reach the 5 minutes of a question; then there is no answer.
- The server is a program of others that is told to use no network. Minutiae cannot prove that it obeys. A firewall rule that forbids it the network can.
- Outside Windows the server can stay when Minutiae is killed by force. Another program of the same user can read the memory and the environment of the server, as it can read the case.
- The server and the libraries beside it are hashed before the start, but only the model file is held open and compared again after it. A program of the same user could take the port in the moment before the server does; then the key of this run goes to it.
- The same question can get another answer on other hardware or with another server, though the temperature is 0 and the seed fixed.
- The questions are in the audit log, which is never changed. Text of the case that the model was shown is in the transcripts under `ai/`; a report leaves the transcripts out, but it prints the audit log: the questions, the ids of the cited records and the reasons of failures are in every report. The reason of a failure can hold up to 2 KiB of what the server said last, which can be text of the case.
