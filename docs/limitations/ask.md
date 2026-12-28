# Limitations: questions to a language model

What the current build does not do, does approximately, or has not validated, for `internal/ask`, `internal/llm` and the `ask` command. Part of the [known limitations](../limitations.md), which say how to add or close an item.

- An answer is a lead. Minutiae checks that a cited record exists and was read, not that the sentence follows from it. Read the cited records.
- The model can choose a wrong search, for example the wrong direction or period. "Counted by Minutiae" says what was counted: compare it with the question.
- A search that finds nothing says only that these words, this person and this period have no match. The model may have looked for the wrong word.
- The check of numbers compares forms, not meaning: a number that stands in a cited record for something else is not marked, and a right one that the model computed or rounded is. Numbers in words are compared from two to twelve, in English; months by their English names.
- Only the records are searched: no pictures, no sound, no bytes of artifacts, and nothing by meaning. An artifact no parser read is not in an answer, and that is not said.
- All times are UTC. The model is told so; a question in local time is not converted.
- A record is shown to the model with 300 characters of its text, one opened alone with 2,000. A cut is marked to the model.
- A search by person or direction reads every record the other filters leave. In a very large case it can reach the 5 minutes of a question; then there is no answer.
- The server is a program of others that is told to use no network. Minutiae cannot prove that it obeys. A firewall rule that forbids it the network can.
- Outside Windows the server can stay when Minutiae is killed by force. Another program of the same user can read the memory and the environment of the server, as it can read the case.
- The same question can get another answer on other hardware or with another server, though the temperature is 0 and the seed fixed.
- The questions are in the audit log, which is never changed. Text of the case that the model was shown is in the transcripts under `ai/`; a report leaves both the transcripts and what they say out.
