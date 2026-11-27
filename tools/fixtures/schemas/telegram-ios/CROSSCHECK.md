# Telegram iOS Postbox facts cross-check (plan 4I6)

The type-hash table `typehashes.tsv`, the key table `keys.tsv` and the pinned facts `facts.tsv` of this directory,
checked by `tools/fixtures/telegram_ios_facts.py` against the app source of the repository TelegramMessenger/Telegram-iOS
(GPL) at six commits: the pin `24638bc` and the tags `release-5.11`, `release-7.3.1`, `release-9.4.1`, `release-11.5` and
`release-12.6`, one `--check` run per commit. The sources were fetched on 2026-11-27 with a blobless `git` clone and a
generic user agent; each file was read with `git show <commit>:<path>` into scratch and is not in the repository. Every
file the script read is pinned below by its path at that commit and its SHA-256. Sources are untrusted text: the script
reads them with regular expressions and never runs them. Facts only (class names, hashes, key strings, value types,
layouts, `file:line`): no code is copied.

Type hashes: MurmurHash3 x86-32 of the UTF-8 type name, seed 0xF7CA7FD2, written from the published algorithm. A nested
class (`Outer.Inner`) is hashed by its unqualified name `Inner`, which is what the interpolation `"\(type)"` is assumed to
render (from memory, design Q6): those rows are `nested-unverified` and are never mapped. Sealed rows are named by
design §12, not inferred; a sealed class no pin declares (`SecretChatKeychain`, `SecretChatKey`,
`SecretFileEncryptionKey`) is cited at its declaration. A class only a tag declares is `historical`, cited at the
newest tag declaring it. Classes declared only under test directories are not rows.

Verdicts: `verified` = recomputed from the sources and equal; `MANUAL, read by hand at <file>:<line>` = a hand-read
fact (the units of ruling Q15 and the sealed encode sites of ruling B11) whose cited line exists and, for a sealed
site, holds the encoder call of its form. Any other verdict is a failed check, on which the script exits 1; each report
ends with its count of failed checks, zero at every commit. Row kinds: `file` (a fetched file),
`member` (a class declared at that commit is a typehashes row naming it), `hash` (a row cited at that commit: hash,
rendering, status, line), `key` (a keys.tsv row's cell for that commit), `fact` (a facts.tsv row of that commit).

## Pin 24638bc

Commit 24638bc69bd083981b178dd1e7f921eebbf7fc46 (`master` tip of 2026-11-27, the recon's pin).

Fetched files (path at this pin, SHA-256):

| file | path | sha256 |
|---|---|---|
| file | submodules/CallListUI/Sources/CallListCallItem.swift | 6d653359e408e7a310414d553d9ace52ae29fe3d313d5147288b023950ae03db |
| file | submodules/GalleryUI/Sources/SecretMediaPreviewController.swift | 45f4af91bc35d303d77773077be11f3aaa317633c8a0acd8afa598a13e53f238 |
| file | submodules/LocationUI/Sources/LocationLiveListItem.swift | 6ce1b1b9219890ad436230f1d56f21340011b47e4b2b90543af2543d82cae68a |
| file | submodules/MurMurHash32/Sources/MurMurHash32.m | dda11ad6fbb06eb55cb454d2cd087353befead966d9c1963a5ba4a398c7680ff |
| file | submodules/Postbox/Sources/Coding.swift | 33a43a51e3cea199af4fead0a64d85e711490360683e90313e8c7eb2bac41131 |
| file | submodules/Postbox/Sources/ContactTable.swift | d4baf2d506f08422c6d75344a7f128522612f7a13445c0ac754de4db295fca06 |
| file | submodules/Postbox/Sources/Message.swift | c382cdf51199878336bf65c396cc56aeebaf74685b00a941211676e07c2e476e |
| file | submodules/Postbox/Sources/MessageHistoryTable.swift | 57b91596634d13041b49a6a6397c45865b119feb4a544ab83029c40908014bf2 |
| file | submodules/Postbox/Sources/MetadataTable.swift | 16fd79841aaebcee59163217a92dec53611082e0e1c15736b670d7b53859be17 |
| file | submodules/Postbox/Sources/Peer.swift | a7605153677483271c3a602129985fd9f2514bfad22f77e182e0f5089464723a |
| file | submodules/Postbox/Sources/PeerChatStateTable.swift | a9c25f7e5ccab7136466e24bb6940cd9206a3adab2e3f9eeffa7299cee5ae6f1 |
| file | submodules/Postbox/Sources/PeerOperationLogTable.swift | 70122e748ef0e5ac058c781ecb0f7825b82568f6757d946cab0ea47a78151341 |
| file | submodules/Postbox/Sources/PeerTable.swift | 204e3ab5964e4a7aac791970ff3d07ea4c3057a1469fbe58ed16c38e19e84335 |
| file | submodules/Postbox/Sources/Postbox.swift | a0aec2e00029cd01793838e4e28a50df873afc2abd147fad92c160e58f3fe0b1 |
| file | submodules/Postbox/Sources/PreferencesEntry.swift | 66f8d03c6f71407fc8f180e7f9dc083d679785118c32b4ece8cda35629ba0346 |
| file | submodules/Postbox/Sources/SqliteValueBox.swift | b073e82d1c68e21e0816b31c0fe8f1365c42284c59838546522031f21101722f |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxEncoder.swift | d1b20346e192def5fbc8361c560f89f0008d1e87ce95b8cbab95d078d4e26f96 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxKeyedEncodingContainer.swift | b1d36dd0b40304cde9e85c65f683c8b36d7970a05fa77de4ece555b6b737c055 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxSingleValueEncodingContainer.swift | 2563434f8f9487857f8f35130afcdbecb406c12414ccd4cf149dae1b78b13495 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxUnkeyedEncodingContainer.swift | b19adce7b225d90a6fadb19e4cd2cab8ad7d484f395e8942f9b51c3b185e2f16 |
| file | submodules/Postbox/Sources/ValueBox.swift | 42ad37bcbd8d85d94991eaae0eab40dcc8e7c027fbc0cf84887d1294842e7a11 |
| file | submodules/Postbox/Sources/ValueBoxKey.swift | fafd6c410065a4cca9893f64ec052a946d1e0c9145afaf5e126e90da74f4ace2 |
| file | submodules/TelegramCore/Sources/Account/AccountManager.swift | 179b27bbf3efca1471eeeb80f58afea1ed274fb1e16bf5064595694e83223ead |
| file | submodules/TelegramCore/Sources/ApiUtils/StoreMessage_Telegram.swift | d894dfd5b43ebc6e7d4d0eaad7d10d2bfa3a427de54557852e200ec7ef87be40 |
| file | submodules/TelegramCore/Sources/PendingMessages/EnqueueMessage.swift | 217cf6e9e1d08a6a822a8f033e29e40517a834869797c3e359d1b80da5ca0ff4 |
| file | submodules/TelegramCore/Sources/State/AccountViewTracker.swift | edb5bffa6f515a91c518c3d27d5e4f0035849dbef54598e1be8ee9e966dff37e |
| file | submodules/TelegramCore/Sources/State/ManagedAutoremoveMessageOperations.swift | 326b3015ff1275df3970f0b53c6dbc9972a35c46cac4ab7f66e3fe84532b107e |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_AuthorizedAccountState.swift | 3d4526be047554f568c92b2c9525e95c54f6c120665cbd6bb4cd26c20cc9cc51 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift | a37145040d31d9c5e8ccefb97dd0da6b8c3f854cce52e73586527542ae2c2cc8 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_CloudFileMediaResource.swift | 5d9d9f4d074062519f9e9b8dace0e16ec2ae7c2f04ae3a44ec89bcd2ea0c894d |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift | 93983563f61c77bd15e966e58ccafee0eb53747ad1c334a7b64808568733339a |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift | 8fe7fde3dcc95f8d29f50a3c6a571eb0662a7dcbe08e29145e38282e6256eb5b |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift | a8e1fe591f43e322ec89d42772f25173880d5d253bd3922a7ee314d19c2d6f8e |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatIncomingDecryptedOperation.swift | 207c847d64ff9eeef2064f53852540b6bc7a203731fcad23a9431156153f3ea6 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatIncomingEncryptedOperation.swift | ab4a0aa2294d84c43b219d84d0340b41a9536454e4e9b8572ae2fadfe280a7a0 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatKeychain.swift | 8154e31d352dcc34dcdf47d2463812893864eccb8d0d667c1f91167f670c3f7d |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatOutgoingOperation.swift | 644b5fd139845c6a6b9c5f6ca99b142db954a0b9c93d051e73b81f8937ab1fae |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatState.swift | 2483541af7a83368495bb007109aebeadf3e2cdba43926dc51d27296451af441 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretFileEncryptionKey.swift | eaa66abf3e70a2fbb217dedae6a73b75d535dccd77dd7f70e83caae2cd787aa2 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift | d1a803e8baca25a126fdf0f19acbc3bb980d1e1f44e9c9b5b7ef331cfdf27dc8 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift | 3fb83741241665ee71e65f8c5423888eb91ab012cfee579d00a44401c4f035c2 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift | d61b451a275fb4df07a2c15feeebb7dcee1fdff2ee6be66b3bffca20ea95731e |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift | 5ca006fc8898f79a5a3c4d4f1eda6e17fa66fc755f250f26f525add7210e4a34 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift | 125861f8ddd39af6277ef6520735cf325795736e01e96d85248e52bba568ea9a |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaImage.swift | a75658be7bc4a93908dfb95a3521ee01afdb40cf165d153c33e1332e6d818355 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift | 5eeb7918e610276b0f996ad9cabc5a8fc4002d7b8dd7c4a3f82f8aff846da7a5 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift | d1d090f81611deeecfad97d9f131ae1b8221f613c1dde5d65916854673aed5fc |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_UnauthorizedAccountState.swift | c9eeaafbba0d1b0a2acaa3eaa65ffc3160adf9be2d456e37ee1ac8e14b2c0c1a |
| file | submodules/TelegramCore/Sources/TelegramEngine/Utils/EnginePostboxCoding.swift | d6b67a8397271403c5f611cf23a68217953a3c3e1000c9a5805bd028e1231247 |
| file | submodules/TelegramCore/Sources/UpdatePeers.swift | 37b3534ad5bbe56c4588e2b08bf222c225983a1ffe84e408ea8823a84409ad80 |
| file | submodules/TelegramPresentationData/Sources/NumericFormat.swift | 5e8f7ed55fa68bd335e408af1006d4369dd688fde69f3fa2f999200e9b0db09b |
| file | submodules/TelegramStringFormatting/Sources/DateFormat.swift | fbd6a2edc316cbc785082917b7d9e4f502e847eb1a003a7d48e26747350343ac |
| file | submodules/TelegramUI/Components/Chat/ChatMessageItemView/Sources/ChatMessageItemView.swift | 809c3e54a30b924f1d548225590d993ee0a4386a89ae0659d9ca7c1675d632c9 |
| file | submodules/TelegramUI/Components/Stars/StarsTransactionScreen/Sources/StarsTransactionScreen.swift | d01049124d68caf66761724c61f2089e1d8b70589dad85b407623756cc9b28d6 |
| file | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift | a6bc37e7262a5f36e8f639665ecf822054e4cec419c522a452d0a940bd791dee |

| check | row | verdict | evidence |
|---|---|---|---|
| member | AudioTranscriptionMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:219 |
| member | AuthSessionInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:224 |
| member | AuthorSignatureMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:176 |
| member | AuthorizedAccountState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:90 |
| member | AutoclearTimeoutMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:156 |
| member | AutoremoveTimeoutMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:155 |
| member | BoostCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:119 |
| member | BotInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:125 |
| member | CachedChannelData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:127 |
| member | CachedCommunityData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:128 |
| member | CachedGroupData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:126 |
| member | CachedSecretChatData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:175 |
| member | CachedUserData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:124 |
| member | ChannelMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:173 |
| member | ChannelState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:102 |
| member | CloudChatClearHistoryOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:160 |
| member | CloudChatRemoveChatOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:157 |
| member | CloudChatRemoveMessagesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:154 |
| member | CloudDocumentMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:115 |
| member | CloudDocumentSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:194 |
| member | CloudFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:101 |
| member | CloudPeerPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:195 |
| member | CloudPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:193 |
| member | CloudStickerPackThumbnailMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:196 |
| member | ConsumableContentMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:162 |
| member | ConsumablePersonalMentionMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:178 |
| member | ConsumePersonalMessageAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:179 |
| member | ContentRequiresValidationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:197 |
| member | DerivedDataMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:237 |
| member | EditedMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:142 |
| member | EffectMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:240 |
| member | EmbeddedMediaStickersMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:205 |
| member | EmojiKeywordCollectionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:190 |
| member | EmojiKeywordItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:191 |
| member | EmojiSearchQueryMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:214 |
| member | EmptyMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:147 |
| member | EphemeralMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:136 |
| member | EphemeralOutgoingMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:138 |
| member | EphemeralReplacementMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:137 |
| member | FactCheckMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:241 |
| member | ForwardCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:118 |
| member | ForwardOptionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:216 |
| member | ForwardSourceInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:139 |
| member | ForwardVideoTimestampAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:218 |
| member | GuestChatMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:253 |
| member | HttpReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:145 |
| member | ICloudFileResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:22 |
| member | InlineBotMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:104 |
| member | InlineBusinessBotMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:105 |
| member | InvertMediaMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:236 |
| member | LocalFileAudioMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:19 |
| member | LocalFileGifMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:20 |
| member | LocalFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:130 |
| member | LocalFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:133 |
| member | LocalFileVideoMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:18 |
| member | MapGeoAddress | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:232 |
| member | MapVenue | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:231 |
| member | MediaSpoilerMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:223 |
| member | NonPremiumMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:220 |
| member | NotificationInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:121 |
| member | OutgoingChatContextResultMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:144 |
| member | OutgoingContentInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:161 |
| member | OutgoingMessageInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:134 |
| member | OutgoingQuickReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:239 |
| member | OutgoingScheduleInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:199 |
| member | PaidStarsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:244 |
| member | ParticipantRankMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:120 |
| member | PeerAccessRestrictionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:211 |
| member | PeerGroupMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:174 |
| member | PendingProcessingMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:198 |
| member | PendingReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:113 |
| member | PendingStarsReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:114 |
| member | PendingWalletTransferMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:135 |
| member | PhotoLibraryMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:21 |
| member | PostponeSendPaidMessageAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:202 |
| member | PromoChatListItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:209 |
| member | PublishedSuggestedPostMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:249 |
| member | QuotedReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:109 |
| member | ReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:112 |
| member | ReadReactionAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:180 |
| member | RegularChatState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:103 |
| member | ReplyMarkupMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:143 |
| member | ReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:108 |
| member | ReplyStoryAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:110 |
| member | ReplyThreadMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:111 |
| member | ReportDeliveryMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:243 |
| member | RestrictedContentMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:203 |
| member | RichTextMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:107 |
| member | ScheduledRepeatAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:251 |
| member | SecretChatIncomingDecryptedOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:151 |
| member | SecretChatIncomingEncryptedOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:150 |
| member | SecretChatOutgoingOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:152 |
| member | SecretChatState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:149 |
| member | SecretFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:153 |
| member | SecureFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:183 |
| member | SendAsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:217 |
| member | SendScheduledMessageImmediatelyAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:204 |
| member | SendStarsReactionsAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:201 |
| member | SourceAuthorInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:141 |
| member | SourceReferenceMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:140 |
| member | StickerPackCollectionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:131 |
| member | StickerPackItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:132 |
| member | SuggestedPostMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:248 |
| member | SummarizationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:252 |
| member | SynchronizeAppLogEventsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:186 |
| member | SynchronizeAutosaveItemOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:227 |
| member | SynchronizeChatInputStateOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:168 |
| member | SynchronizeChatListFiltersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:208 |
| member | SynchronizeConsumeMessageContentsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:159 |
| member | SynchronizeEmojiKeywordsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:192 |
| member | SynchronizeGroupedPeersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:181 |
| member | SynchronizeInstalledStickerPacksOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:166 |
| member | SynchronizeLocalizationUpdatesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:172 |
| member | SynchronizeMarkAllUnseenPersonalMessagesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:184 |
| member | SynchronizeMarkAllUnseenReactionsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:185 |
| member | SynchronizeMarkFeaturedStickerPacksAsSeenOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:167 |
| member | SynchronizePeerStoriesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:230 |
| member | SynchronizePinnedChatsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:158 |
| member | SynchronizeRecentlyUsedMediaOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:171 |
| member | SynchronizeSavedGifsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:169 |
| member | SynchronizeSavedStickersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:170 |
| member | SynchronizeViewStoriesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:229 |
| member | TelegramApplicationIcons | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:238 |
| member | TelegramChannel | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:93 |
| member | TelegramCommunity | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:94 |
| member | TelegramDeviceContactImportedData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:182 |
| member | TelegramExtendedMedia | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:221 |
| member | TelegramGroup | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:92 |
| member | TelegramMediaAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:122 |
| member | TelegramMediaContact | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:97 |
| member | TelegramMediaDice | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:207 |
| member | TelegramMediaExpiredContent | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:177 |
| member | TelegramMediaFile | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:99 |
| member | TelegramMediaFile.VideoThumbnail | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:210 |
| member | TelegramMediaFileAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:100 |
| member | TelegramMediaGame | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:163 |
| member | TelegramMediaGiveaway | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:233 |
| member | TelegramMediaGiveawayResults | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:234 |
| member | TelegramMediaImage | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:95 |
| member | TelegramMediaImage.VideoRepresentation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:212 |
| member | TelegramMediaImageRepresentation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:96 |
| member | TelegramMediaInvoice | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:164 |
| member | TelegramMediaLiveStream | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:250 |
| member | TelegramMediaMap | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:98 |
| member | TelegramMediaPaidContent | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:242 |
| member | TelegramMediaPoll | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:187 |
| member | TelegramMediaStory | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:228 |
| member | TelegramMediaTodo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:245 |
| member | TelegramMediaTodo.Completion | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:247 |
| member | TelegramMediaTodo.Item | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:246 |
| member | TelegramMediaUnsupported | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:188 |
| member | TelegramMediaWebFile | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:165 |
| member | TelegramMediaWebpage | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:116 |
| member | TelegramMediaWebpageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:206 |
| member | TelegramMediaWidget | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:189 |
| member | TelegramPeerNotificationSettings | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:123 |
| member | TelegramPeerUsername | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:222 |
| member | TelegramSecretChat | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:148 |
| member | TelegramUser | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:91 |
| member | TelegramUserPresence | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:129 |
| member | TextEntitiesMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:106 |
| member | TranslationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:225 |
| member | TranslationMessageAttribute.Additional | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:226 |
| member | UnauthorizedAccountState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:89 |
| member | UpdateMessageReactionsAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:200 |
| member | ValidationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:213 |
| member | VideoLibraryMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:17 |
| member | ViewCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:117 |
| member | WallpaperDataResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:215 |
| member | WebFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:146 |
| member | WebpagePreviewMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:235 |
| hash | AudioTranscriptionMessageAttribute | verified | 0x808a1d9c submodules/TelegramCore/Sources/Account/AccountManager.swift:219@24638bc |
| hash | AuthSessionInfoAttribute | verified | 0x67cf26bb submodules/TelegramCore/Sources/Account/AccountManager.swift:224@24638bc |
| hash | AuthorSignatureMessageAttribute | verified | 0x60573013 submodules/TelegramCore/Sources/Account/AccountManager.swift:176@24638bc |
| hash | AuthorizedAccountState | verified | 0x5f710306 submodules/TelegramCore/Sources/Account/AccountManager.swift:90@24638bc |
| hash | AutoclearTimeoutMessageAttribute | verified | 0x5a18f7fc submodules/TelegramCore/Sources/Account/AccountManager.swift:156@24638bc |
| hash | AutoremoveTimeoutMessageAttribute | verified | 0x801ecc4b submodules/TelegramCore/Sources/Account/AccountManager.swift:155@24638bc |
| hash | BoostCountMessageAttribute | verified | 0xec48d103 submodules/TelegramCore/Sources/Account/AccountManager.swift:119@24638bc |
| hash | BotInfo | verified | 0xee4b5dc1 submodules/TelegramCore/Sources/Account/AccountManager.swift:125@24638bc |
| hash | CachedChannelData | verified | 0x16c21555 submodules/TelegramCore/Sources/Account/AccountManager.swift:127@24638bc |
| hash | CachedCommunityData | verified | 0xaf87aadf submodules/TelegramCore/Sources/Account/AccountManager.swift:128@24638bc |
| hash | CachedGroupData | verified | 0xa92de821 submodules/TelegramCore/Sources/Account/AccountManager.swift:126@24638bc |
| hash | CachedSecretChatData | verified | 0x4e6fd04b submodules/TelegramCore/Sources/Account/AccountManager.swift:175@24638bc |
| hash | CachedUserData | verified | 0x761f9d91 submodules/TelegramCore/Sources/Account/AccountManager.swift:124@24638bc |
| hash | ChannelMessageStateVersionAttribute | verified | 0x3ae32b7e submodules/TelegramCore/Sources/Account/AccountManager.swift:173@24638bc |
| hash | ChannelState | verified | 0x77749399 submodules/TelegramCore/Sources/Account/AccountManager.swift:102@24638bc |
| hash | CloudChatClearHistoryOperation | verified | 0xcefdf5e7 submodules/TelegramCore/Sources/Account/AccountManager.swift:160@24638bc |
| hash | CloudChatRemoveChatOperation | verified | 0xe77a06a8 submodules/TelegramCore/Sources/Account/AccountManager.swift:157@24638bc |
| hash | CloudChatRemoveMessagesOperation | verified | 0x88fb5b0a submodules/TelegramCore/Sources/Account/AccountManager.swift:154@24638bc |
| hash | CloudDocumentMediaResource | verified | 0x1d005a46 submodules/TelegramCore/Sources/Account/AccountManager.swift:115@24638bc |
| hash | CloudDocumentSizeMediaResource | verified | 0x81163a0c submodules/TelegramCore/Sources/Account/AccountManager.swift:194@24638bc |
| hash | CloudFileMediaResource | verified | 0xdfdbbb5c submodules/TelegramCore/Sources/Account/AccountManager.swift:101@24638bc |
| hash | CloudPeerPhotoSizeMediaResource | verified | 0x37053e89 submodules/TelegramCore/Sources/Account/AccountManager.swift:195@24638bc |
| hash | CloudPhotoSizeMediaResource | verified | 0x491f5c16 submodules/TelegramCore/Sources/Account/AccountManager.swift:193@24638bc |
| hash | CloudStickerPackThumbnailMediaResource | verified | 0xe52a7d65 submodules/TelegramCore/Sources/Account/AccountManager.swift:196@24638bc |
| hash | ConsumableContentMessageAttribute | verified | 0xdc69abb0 submodules/TelegramCore/Sources/Account/AccountManager.swift:162@24638bc |
| hash | ConsumablePersonalMentionMessageAttribute | verified | 0xeda7c946 submodules/TelegramCore/Sources/Account/AccountManager.swift:178@24638bc |
| hash | ConsumePersonalMessageAction | verified | 0x5df8096f submodules/TelegramCore/Sources/Account/AccountManager.swift:179@24638bc |
| hash | ContentRequiresValidationMessageAttribute | verified | 0xa69e26c2 submodules/TelegramCore/Sources/Account/AccountManager.swift:197@24638bc |
| hash | DerivedDataMessageAttribute | verified | 0xf5844274 submodules/TelegramCore/Sources/Account/AccountManager.swift:237@24638bc |
| hash | EditedMessageAttribute | verified | 0x924f2119 submodules/TelegramCore/Sources/Account/AccountManager.swift:142@24638bc |
| hash | EffectMessageAttribute | verified | 0x2d94fecd submodules/TelegramCore/Sources/Account/AccountManager.swift:240@24638bc |
| hash | EmbeddedMediaStickersMessageAttribute | verified | 0x887d2b9b submodules/TelegramCore/Sources/Account/AccountManager.swift:205@24638bc |
| hash | EmojiKeywordCollectionInfo | verified | 0x27a48a62 submodules/TelegramCore/Sources/Account/AccountManager.swift:190@24638bc |
| hash | EmojiKeywordItem | verified | 0xbf90215c submodules/TelegramCore/Sources/Account/AccountManager.swift:191@24638bc |
| hash | EmojiSearchQueryMessageAttribute | verified | 0x96065bbb submodules/TelegramCore/Sources/Account/AccountManager.swift:214@24638bc |
| hash | EmptyMediaResource | verified | 0xae544c94 submodules/TelegramCore/Sources/Account/AccountManager.swift:147@24638bc |
| hash | EphemeralMessageAttribute | verified | 0x24382212 submodules/TelegramCore/Sources/Account/AccountManager.swift:136@24638bc |
| hash | EphemeralOutgoingMessageAttribute | verified | 0xf83c40c9 submodules/TelegramCore/Sources/Account/AccountManager.swift:138@24638bc |
| hash | EphemeralReplacementMessageAttribute | verified | 0xcf716715 submodules/TelegramCore/Sources/Account/AccountManager.swift:137@24638bc |
| hash | FactCheckMessageAttribute | verified | 0xd9c8a93c submodules/TelegramCore/Sources/Account/AccountManager.swift:241@24638bc |
| hash | ForwardCountMessageAttribute | verified | 0x8bfa17a7 submodules/TelegramCore/Sources/Account/AccountManager.swift:118@24638bc |
| hash | ForwardOptionsMessageAttribute | verified | 0xfdb54020 submodules/TelegramCore/Sources/Account/AccountManager.swift:216@24638bc |
| hash | ForwardSourceInfoAttribute | verified | 0x7f3c9c0d submodules/TelegramCore/Sources/Account/AccountManager.swift:139@24638bc |
| hash | ForwardVideoTimestampAttribute | verified | 0x61a2c426 submodules/TelegramCore/Sources/Account/AccountManager.swift:218@24638bc |
| hash | GuestChatMessageAttribute | verified | 0x49c68d7b submodules/TelegramCore/Sources/Account/AccountManager.swift:253@24638bc |
| hash | HttpReferenceMediaResource | verified | 0x9b81e072 submodules/TelegramCore/Sources/Account/AccountManager.swift:145@24638bc |
| hash | ICloudFileResource | verified | 0xf5285714 submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:22@24638bc |
| hash | InlineBotMessageAttribute | verified | 0x37edc020 submodules/TelegramCore/Sources/Account/AccountManager.swift:104@24638bc |
| hash | InlineBusinessBotMessageAttribute | verified | 0xc1ce115a submodules/TelegramCore/Sources/Account/AccountManager.swift:105@24638bc |
| hash | InvertMediaMessageAttribute | verified | 0x19e88c21 submodules/TelegramCore/Sources/Account/AccountManager.swift:236@24638bc |
| hash | LocalFileAudioMediaResource | verified | 0xcbdee2e9 submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:19@24638bc |
| hash | LocalFileGifMediaResource | verified | 0x5a14757e submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:20@24638bc |
| hash | LocalFileMediaResource | verified | 0x2a6d2dd5 submodules/TelegramCore/Sources/Account/AccountManager.swift:130@24638bc |
| hash | LocalFileReferenceMediaResource | verified | 0x6f5eebee submodules/TelegramCore/Sources/Account/AccountManager.swift:133@24638bc |
| hash | LocalFileVideoMediaResource | verified | 0xc0259fc2 submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:18@24638bc |
| hash | MapGeoAddress | verified | 0x8e5b9ca3 submodules/TelegramCore/Sources/Account/AccountManager.swift:232@24638bc |
| hash | MapVenue | verified | 0x23a0c558 submodules/TelegramCore/Sources/Account/AccountManager.swift:231@24638bc |
| hash | MediaSpoilerMessageAttribute | verified | 0x90cc0363 submodules/TelegramCore/Sources/Account/AccountManager.swift:223@24638bc |
| hash | NonPremiumMessageAttribute | verified | 0x4393a95d submodules/TelegramCore/Sources/Account/AccountManager.swift:220@24638bc |
| hash | NotificationInfoMessageAttribute | verified | 0x398498e3 submodules/TelegramCore/Sources/Account/AccountManager.swift:121@24638bc |
| hash | OutgoingChatContextResultMessageAttribute | verified | 0x15aee0d5 submodules/TelegramCore/Sources/Account/AccountManager.swift:144@24638bc |
| hash | OutgoingContentInfoMessageAttribute | verified | 0xbf426a18 submodules/TelegramCore/Sources/Account/AccountManager.swift:161@24638bc |
| hash | OutgoingMessageInfoAttribute | verified | 0xc0eb89dc submodules/TelegramCore/Sources/Account/AccountManager.swift:134@24638bc |
| hash | OutgoingQuickReplyMessageAttribute | verified | 0x1ca59b22 submodules/TelegramCore/Sources/Account/AccountManager.swift:239@24638bc |
| hash | OutgoingScheduleInfoMessageAttribute | verified | 0x4291f60f submodules/TelegramCore/Sources/Account/AccountManager.swift:199@24638bc |
| hash | PaidStarsMessageAttribute | verified | 0x56f33d1c submodules/TelegramCore/Sources/Account/AccountManager.swift:244@24638bc |
| hash | ParticipantRankMessageAttribute | verified | 0x217fd0f4 submodules/TelegramCore/Sources/Account/AccountManager.swift:120@24638bc |
| hash | PeerAccessRestrictionInfo | verified | 0x01e7d9ad submodules/TelegramCore/Sources/Account/AccountManager.swift:211@24638bc |
| hash | PeerGroupMessageStateVersionAttribute | verified | 0x81cb85ca submodules/TelegramCore/Sources/Account/AccountManager.swift:174@24638bc |
| hash | PendingProcessingMessageAttribute | verified | 0xdd54208c submodules/TelegramCore/Sources/Account/AccountManager.swift:198@24638bc |
| hash | PendingReactionsMessageAttribute | verified | 0x37383bd0 submodules/TelegramCore/Sources/Account/AccountManager.swift:113@24638bc |
| hash | PendingStarsReactionsMessageAttribute | verified | 0x4c161b4b submodules/TelegramCore/Sources/Account/AccountManager.swift:114@24638bc |
| hash | PendingWalletTransferMessageAttribute | verified | 0xba9cda98 submodules/TelegramCore/Sources/Account/AccountManager.swift:135@24638bc |
| hash | PhotoLibraryMediaResource | verified | 0x8ac32717 submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:21@24638bc |
| hash | PostponeSendPaidMessageAction | verified | 0xfa2d179c submodules/TelegramCore/Sources/Account/AccountManager.swift:202@24638bc |
| hash | PromoChatListItem | verified | 0xd8d7afd9 submodules/TelegramCore/Sources/Account/AccountManager.swift:209@24638bc |
| hash | PublishedSuggestedPostMessageAttribute | verified | 0x19dd4777 submodules/TelegramCore/Sources/Account/AccountManager.swift:249@24638bc |
| hash | QuotedReplyMessageAttribute | verified | 0x18b10932 submodules/TelegramCore/Sources/Account/AccountManager.swift:109@24638bc |
| hash | ReactionsMessageAttribute | verified | 0x0c936946 submodules/TelegramCore/Sources/Account/AccountManager.swift:112@24638bc |
| hash | ReadReactionAction | verified | 0x7bcf2f2a submodules/TelegramCore/Sources/Account/AccountManager.swift:180@24638bc |
| hash | RegularChatState | verified | 0x30e9f833 submodules/TelegramCore/Sources/Account/AccountManager.swift:103@24638bc |
| hash | ReplyMarkupMessageAttribute | verified | 0xe632adbd submodules/TelegramCore/Sources/Account/AccountManager.swift:143@24638bc |
| hash | ReplyMessageAttribute | verified | 0x1c7dc1fd submodules/TelegramCore/Sources/Account/AccountManager.swift:108@24638bc |
| hash | ReplyStoryAttribute | verified | 0x2fee0009 submodules/TelegramCore/Sources/Account/AccountManager.swift:110@24638bc |
| hash | ReplyThreadMessageAttribute | verified | 0x6c45b234 submodules/TelegramCore/Sources/Account/AccountManager.swift:111@24638bc |
| hash | ReportDeliveryMessageAttribute | verified | 0x963f2a73 submodules/TelegramCore/Sources/Account/AccountManager.swift:243@24638bc |
| hash | RestrictedContentMessageAttribute | verified | 0xbaecae6a submodules/TelegramCore/Sources/Account/AccountManager.swift:203@24638bc |
| hash | RichTextMessageAttribute | verified | 0x797a1832 submodules/TelegramCore/Sources/Account/AccountManager.swift:107@24638bc |
| hash | ScheduledRepeatAttribute | verified | 0xc838edd6 submodules/TelegramCore/Sources/Account/AccountManager.swift:251@24638bc |
| hash | SecretChatIncomingDecryptedOperation | verified | 0xbd1066aa submodules/TelegramCore/Sources/Account/AccountManager.swift:151@24638bc |
| hash | SecretChatIncomingEncryptedOperation | verified | 0x83946eee submodules/TelegramCore/Sources/Account/AccountManager.swift:150@24638bc |
| hash | SecretChatKey | verified | 0xb8725e29 submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatKeychain.swift:48@24638bc |
| hash | SecretChatKeychain | verified | 0x957fd47c submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatKeychain.swift:93@24638bc |
| hash | SecretChatOutgoingOperation | verified | 0x32d0dea2 submodules/TelegramCore/Sources/Account/AccountManager.swift:152@24638bc |
| hash | SecretChatState | verified | 0x1db56678 submodules/TelegramCore/Sources/Account/AccountManager.swift:149@24638bc |
| hash | SecretFileEncryptionKey | verified | 0xae63f0d9 submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretFileEncryptionKey.swift:4@24638bc |
| hash | SecretFileMediaResource | verified | 0x7af39691 submodules/TelegramCore/Sources/Account/AccountManager.swift:153@24638bc |
| hash | SecureFileMediaResource | verified | 0xba282e1d submodules/TelegramCore/Sources/Account/AccountManager.swift:183@24638bc |
| hash | SendAsMessageAttribute | verified | 0x23e471e3 submodules/TelegramCore/Sources/Account/AccountManager.swift:217@24638bc |
| hash | SendScheduledMessageImmediatelyAction | verified | 0x2fc8498a submodules/TelegramCore/Sources/Account/AccountManager.swift:204@24638bc |
| hash | SendStarsReactionsAction | verified | 0x66af713d submodules/TelegramCore/Sources/Account/AccountManager.swift:201@24638bc |
| hash | SourceAuthorInfoMessageAttribute | verified | 0x1aaf68b4 submodules/TelegramCore/Sources/Account/AccountManager.swift:141@24638bc |
| hash | SourceReferenceMessageAttribute | verified | 0x5d619d43 submodules/TelegramCore/Sources/Account/AccountManager.swift:140@24638bc |
| hash | StickerPackCollectionInfo | verified | 0x7df0a612 submodules/TelegramCore/Sources/Account/AccountManager.swift:131@24638bc |
| hash | StickerPackItem | verified | 0x5033161d submodules/TelegramCore/Sources/Account/AccountManager.swift:132@24638bc |
| hash | SuggestedPostMessageAttribute | verified | 0xaf2aba0c submodules/TelegramCore/Sources/Account/AccountManager.swift:248@24638bc |
| hash | SummarizationMessageAttribute | verified | 0x38e584d7 submodules/TelegramCore/Sources/Account/AccountManager.swift:252@24638bc |
| hash | SynchronizeAppLogEventsOperation | verified | 0x069011b9 submodules/TelegramCore/Sources/Account/AccountManager.swift:186@24638bc |
| hash | SynchronizeAutosaveItemOperation | verified | 0xfdfa7871 submodules/TelegramCore/Sources/Account/AccountManager.swift:227@24638bc |
| hash | SynchronizeChatInputStateOperation | verified | 0xe4efbaae submodules/TelegramCore/Sources/Account/AccountManager.swift:168@24638bc |
| hash | SynchronizeChatListFiltersOperation | verified | 0xe981b154 submodules/TelegramCore/Sources/Account/AccountManager.swift:208@24638bc |
| hash | SynchronizeConsumeMessageContentsOperation | verified | 0x7b0e5eea submodules/TelegramCore/Sources/Account/AccountManager.swift:159@24638bc |
| hash | SynchronizeEmojiKeywordsOperation | verified | 0x89bd78d6 submodules/TelegramCore/Sources/Account/AccountManager.swift:192@24638bc |
| hash | SynchronizeGroupedPeersOperation | verified | 0xa13d2463 submodules/TelegramCore/Sources/Account/AccountManager.swift:181@24638bc |
| hash | SynchronizeInstalledStickerPacksOperation | verified | 0xc8711ab0 submodules/TelegramCore/Sources/Account/AccountManager.swift:166@24638bc |
| hash | SynchronizeLocalizationUpdatesOperation | verified | 0xa03f2b57 submodules/TelegramCore/Sources/Account/AccountManager.swift:172@24638bc |
| hash | SynchronizeMarkAllUnseenPersonalMessagesOperation | verified | 0xce0bac62 submodules/TelegramCore/Sources/Account/AccountManager.swift:184@24638bc |
| hash | SynchronizeMarkAllUnseenReactionsOperation | verified | 0x5cc141db submodules/TelegramCore/Sources/Account/AccountManager.swift:185@24638bc |
| hash | SynchronizeMarkFeaturedStickerPacksAsSeenOperation | verified | 0x8132b83f submodules/TelegramCore/Sources/Account/AccountManager.swift:167@24638bc |
| hash | SynchronizePeerStoriesOperation | verified | 0xcbcf7246 submodules/TelegramCore/Sources/Account/AccountManager.swift:230@24638bc |
| hash | SynchronizePinnedChatsOperation | verified | 0x1f6cd0a0 submodules/TelegramCore/Sources/Account/AccountManager.swift:158@24638bc |
| hash | SynchronizeRecentlyUsedMediaOperation | verified | 0xc0c58e31 submodules/TelegramCore/Sources/Account/AccountManager.swift:171@24638bc |
| hash | SynchronizeSavedGifsOperation | verified | 0x8b5bc1fe submodules/TelegramCore/Sources/Account/AccountManager.swift:169@24638bc |
| hash | SynchronizeSavedStickersOperation | verified | 0xa44d7fc4 submodules/TelegramCore/Sources/Account/AccountManager.swift:170@24638bc |
| hash | SynchronizeViewStoriesOperation | verified | 0xf3c2abd4 submodules/TelegramCore/Sources/Account/AccountManager.swift:229@24638bc |
| hash | TelegramApplicationIcons | verified | 0xf6d38d5a submodules/TelegramCore/Sources/Account/AccountManager.swift:238@24638bc |
| hash | TelegramChannel | verified | 0x636b11da submodules/TelegramCore/Sources/Account/AccountManager.swift:93@24638bc |
| hash | TelegramCommunity | verified | 0x79331218 submodules/TelegramCore/Sources/Account/AccountManager.swift:94@24638bc |
| hash | TelegramDeviceContactImportedData | verified | 0x9de03847 submodules/TelegramCore/Sources/Account/AccountManager.swift:182@24638bc |
| hash | TelegramExtendedMedia | verified | 0x7934b375 submodules/TelegramCore/Sources/Account/AccountManager.swift:221@24638bc |
| hash | TelegramGroup | verified | 0x66a17d51 submodules/TelegramCore/Sources/Account/AccountManager.swift:92@24638bc |
| hash | TelegramMediaAction | verified | 0xbc780781 submodules/TelegramCore/Sources/Account/AccountManager.swift:122@24638bc |
| hash | TelegramMediaContact | verified | 0x02f30fcd submodules/TelegramCore/Sources/Account/AccountManager.swift:97@24638bc |
| hash | TelegramMediaDice | verified | 0xcaaf3f1f submodules/TelegramCore/Sources/Account/AccountManager.swift:207@24638bc |
| hash | TelegramMediaExpiredContent | verified | 0x03b7d68f submodules/TelegramCore/Sources/Account/AccountManager.swift:177@24638bc |
| hash | TelegramMediaFile | verified | 0x27ae4838 submodules/TelegramCore/Sources/Account/AccountManager.swift:99@24638bc |
| hash | TelegramMediaFile.VideoThumbnail | verified | 0xe80f77d9 submodules/TelegramCore/Sources/Account/AccountManager.swift:210@24638bc |
| hash | TelegramMediaFileAttribute | verified | 0x729529e7 submodules/TelegramCore/Sources/Account/AccountManager.swift:100@24638bc |
| hash | TelegramMediaGame | verified | 0x7b22f477 submodules/TelegramCore/Sources/Account/AccountManager.swift:163@24638bc |
| hash | TelegramMediaGiveaway | verified | 0x5da7bc24 submodules/TelegramCore/Sources/Account/AccountManager.swift:233@24638bc |
| hash | TelegramMediaGiveawayResults | verified | 0x5f3164b5 submodules/TelegramCore/Sources/Account/AccountManager.swift:234@24638bc |
| hash | TelegramMediaImage | verified | 0x8bae2094 submodules/TelegramCore/Sources/Account/AccountManager.swift:95@24638bc |
| hash | TelegramMediaImage.VideoRepresentation | verified | 0xec16d69d submodules/TelegramCore/Sources/Account/AccountManager.swift:212@24638bc |
| hash | TelegramMediaImageRepresentation | verified | 0x69c9877e submodules/TelegramCore/Sources/Account/AccountManager.swift:96@24638bc |
| hash | TelegramMediaInvoice | verified | 0x04727712 submodules/TelegramCore/Sources/Account/AccountManager.swift:164@24638bc |
| hash | TelegramMediaLiveStream | verified | 0xc65e07e0 submodules/TelegramCore/Sources/Account/AccountManager.swift:250@24638bc |
| hash | TelegramMediaMap | verified | 0xbc27cb8f submodules/TelegramCore/Sources/Account/AccountManager.swift:98@24638bc |
| hash | TelegramMediaPaidContent | verified | 0x356bba0b submodules/TelegramCore/Sources/Account/AccountManager.swift:242@24638bc |
| hash | TelegramMediaPoll | verified | 0xf61ea3d6 submodules/TelegramCore/Sources/Account/AccountManager.swift:187@24638bc |
| hash | TelegramMediaStory | verified | 0x21a5dbb7 submodules/TelegramCore/Sources/Account/AccountManager.swift:228@24638bc |
| hash | TelegramMediaTodo | verified | 0x9debeb41 submodules/TelegramCore/Sources/Account/AccountManager.swift:245@24638bc |
| hash | TelegramMediaTodo.Completion | verified | 0x08e711f2 submodules/TelegramCore/Sources/Account/AccountManager.swift:247@24638bc |
| hash | TelegramMediaTodo.Item | verified | 0xa6ba0e61 submodules/TelegramCore/Sources/Account/AccountManager.swift:246@24638bc |
| hash | TelegramMediaUnsupported | verified | 0x4979736b submodules/TelegramCore/Sources/Account/AccountManager.swift:188@24638bc |
| hash | TelegramMediaWebFile | verified | 0x64ddc622 submodules/TelegramCore/Sources/Account/AccountManager.swift:165@24638bc |
| hash | TelegramMediaWebpage | verified | 0xd8950654 submodules/TelegramCore/Sources/Account/AccountManager.swift:116@24638bc |
| hash | TelegramMediaWebpageAttribute | verified | 0x2b40d132 submodules/TelegramCore/Sources/Account/AccountManager.swift:206@24638bc |
| hash | TelegramMediaWidget | verified | 0x58a94d5a submodules/TelegramCore/Sources/Account/AccountManager.swift:189@24638bc |
| hash | TelegramPeerNotificationSettings | verified | 0xe7972f66 submodules/TelegramCore/Sources/Account/AccountManager.swift:123@24638bc |
| hash | TelegramPeerUsername | verified | 0x8aaf3536 submodules/TelegramCore/Sources/Account/AccountManager.swift:222@24638bc |
| hash | TelegramSecretChat | verified | 0x21c96e5a submodules/TelegramCore/Sources/Account/AccountManager.swift:148@24638bc |
| hash | TelegramUser | verified | 0x9e68a52b submodules/TelegramCore/Sources/Account/AccountManager.swift:91@24638bc |
| hash | TelegramUserPresence | verified | 0x53ede073 submodules/TelegramCore/Sources/Account/AccountManager.swift:129@24638bc |
| hash | TextEntitiesMessageAttribute | verified | 0xf0ebb0e3 submodules/TelegramCore/Sources/Account/AccountManager.swift:106@24638bc |
| hash | TranslationMessageAttribute | verified | 0x18bddf8d submodules/TelegramCore/Sources/Account/AccountManager.swift:225@24638bc |
| hash | TranslationMessageAttribute.Additional | verified | 0xff595b09 submodules/TelegramCore/Sources/Account/AccountManager.swift:226@24638bc |
| hash | UnauthorizedAccountState | verified | 0xb965cd11 submodules/TelegramCore/Sources/Account/AccountManager.swift:89@24638bc |
| hash | UpdateMessageReactionsAction | verified | 0x21abdccc submodules/TelegramCore/Sources/Account/AccountManager.swift:200@24638bc |
| hash | ValidationMessageAttribute | verified | 0xde02944a submodules/TelegramCore/Sources/Account/AccountManager.swift:213@24638bc |
| hash | VideoLibraryMediaResource | verified | 0x0228b0d6 submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:17@24638bc |
| hash | ViewCountMessageAttribute | verified | 0xc6c667fd submodules/TelegramCore/Sources/Account/AccountManager.swift:117@24638bc |
| hash | WallpaperDataResource | verified | 0x550122ea submodules/TelegramCore/Sources/Account/AccountManager.swift:215@24638bc |
| hash | WebFileReferenceMediaResource | verified | 0x6e3c2d67 submodules/TelegramCore/Sources/Account/AccountManager.swift:146@24638bc |
| hash | WebpagePreviewMessageAttribute | verified | 0xd15b8192 submodules/TelegramCore/Sources/Account/AccountManager.swift:235@24638bc |
| key | TelegramUser i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:306@24638bc |
| key | TelegramUser fn | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:320@24638bc |
| key | TelegramUser ln | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:321@24638bc |
| key | TelegramUser un | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:323@24638bc |
| key | TelegramUser p | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:324@24638bc |
| key | TelegramUser fl | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:336@24638bc |
| key | TelegramUser bi | verified | object submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:328@24638bc |
| key | TelegramUser ah | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:308@24638bc |
| key | TelegramGroup i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:187@24638bc |
| key | TelegramGroup t | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:188@24638bc |
| key | TelegramGroup pc | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:190@24638bc |
| key | TelegramGroup m | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:198@24638bc |
| key | TelegramGroup d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:208@24638bc |
| key | TelegramChannel i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:343@24638bc |
| key | TelegramChannel t | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:355@24638bc |
| key | TelegramChannel un | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:356@24638bc |
| key | TelegramChannel d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:358@24638bc |
| key | TelegramChannel ps | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:360@24638bc |
| key | TelegramChannel fl | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:362@24638bc |
| key | TelegramSecretChat i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:42@24638bc |
| key | TelegramSecretChat r | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:43@24638bc |
| key | TelegramSecretChat d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:46@24638bc |
| key | TelegramSecretChat o | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:47@24638bc |
| key | TelegramSecretChat s | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:48@24638bc |
| key | TelegramSecretChat at | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:50@24638bc |
| key | TelegramSecretChat h | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:45@24638bc |
| key | TelegramMediaAction _rawValue | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:317@24638bc |
| key | TelegramMediaAction i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:350@24638bc |
| key | TelegramMediaAction dr | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:347@24638bc |
| key | TelegramMediaAction d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:350@24638bc |
| key | TelegramMediaAction vc | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:350@24638bc |
| key | TelegramMediaFile mt | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:816@24638bc |
| key | TelegramMediaFile s64 | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:817@24638bc |
| key | TelegramMediaFile s | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:819@24638bc |
| key | TelegramMediaFile at | verified | objectarray submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:824@24638bc |
| key | TelegramMediaFileAttribute t | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:365@24638bc |
| key | TelegramMediaFileAttribute fn | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:368@24638bc |
| key | EditedMessageAttribute d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift:15@24638bc |
| key | EditedMessageAttribute h | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift:16@24638bc |
| key | ReplyMessageAttribute i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift:25@24638bc |
| key | ReplyMessageAttribute p | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift:26@24638bc |
| key | AutoremoveTimeoutMessageAttribute t | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift:31@24638bc |
| key | AutoremoveTimeoutMessageAttribute c | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift:32@24638bc |
| key | TelegramCommunity i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:79@24638bc |
| key | TelegramCommunity ah | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:80@24638bc |
| key | TelegramCommunity aht | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:81@24638bc |
| key | TelegramCommunity t | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:91@24638bc |
| key | TelegramCommunity ph | verified | objectarray submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:92@24638bc |
| key | TelegramCommunity d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:93@24638bc |
| key | TelegramCommunity ps | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:94@24638bc |
| key | TelegramCommunity fl | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:95@24638bc |
| key | TelegramCommunity cid | verified | bool submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:96@24638bc |
| key | TelegramCommunity ar | verified | object submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:97@24638bc |
| key | TelegramCommunity dbr | verified | object submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:98@24638bc |
| fact | table.compact.t0 | verified | rowid at submodules/Postbox/Sources/MetadataTable.swift:13 |
| fact | table.compact.t2 | verified | rowid at submodules/Postbox/Sources/PeerTable.swift:5 |
| fact | table.compact.t7 | verified | rowid at submodules/Postbox/Sources/MessageHistoryTable.swift:70 |
| fact | table.compact.t16 | verified | without-rowid at submodules/Postbox/Sources/ContactTable.swift:5 |
| fact | ddl.binary | verified | CREATE TABLE IF NOT EXISTS t<id> (key BLOB PRIMARY KEY, value BLOB) at submodules/Postbox/Sources/SqliteValueBox.swift:902 |
| fact | ddl.binary.compact | verified | CREATE TABLE IF NOT EXISTS t<id> (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID at submodules/Postbox/Sources/SqliteValueBox.swift:904 |
| fact | ddl.fts | verified | CREATE VIRTUAL TABLE IF NOT EXISTS ft<id> USING fts5(collectionId, itemId, contents, tags) at submodules/Postbox/Sources/SqliteValueBox.swift:918 |
| fact | ddl.int64 | verified | CREATE TABLE IF NOT EXISTS t<id> (key INTEGER PRIMARY KEY, value BLOB) at submodules/Postbox/Sources/SqliteValueBox.swift:909 |
| fact | postbox.version | verified | 25 at submodules/Postbox/Sources/Postbox.swift:1635 |
| fact | entry.layout | verified | type,stable_id,stable_version,data_flags,globally_unique_id,global_tags,grouping_key,group_stable_id,local_tags,thread_id,flags,tags,forward,author,text,attributes,media,media_refs,custom_tags at submodules/Postbox/Sources/MessageHistoryTable.swift:2473 |
| fact | unit.autoremove_countdown | MANUAL, read by hand at submodules/TelegramCore/Sources/State/ManagedAutoremoveMessageOperations.swift:76 | seconds |
| fact | unit.autoremove_timeout | MANUAL, read by hand at submodules/GalleryUI/Sources/SecretMediaPreviewController.swift:332 | seconds |
| fact | unit.call_duration | MANUAL, read by hand at submodules/CallListUI/Sources/CallListCallItem.swift:17 | seconds |
| fact | unit.channel_date | MANUAL, read by hand at submodules/TelegramUI/Components/Stars/StarsTransactionScreen/Sources/StarsTransactionScreen.swift:280 | seconds |
| fact | unit.edit_date | MANUAL, read by hand at submodules/LocationUI/Sources/LocationLiveListItem.swift:184 | seconds |
| fact | unit.forward_date | MANUAL, read by hand at submodules/TelegramCore/Sources/State/AccountViewTracker.swift:565 | seconds |
| fact | unit.group_date | MANUAL, read by hand at submodules/TelegramCore/Sources/UpdatePeers.swift:396 | unestablished |
| fact | unit.key_timestamp | MANUAL, read by hand at submodules/TelegramUI/Components/Chat/ChatMessageItemView/Sources/ChatMessageItemView.swift:453 | seconds |
| fact | unit.secret_chat_date | MANUAL, read by hand at submodules/TelegramCore/Sources/UpdatePeers.swift:443 | unestablished |
| fact | sealed.AuthorizedAccountState.1 | MANUAL, read by hand at submodules/Postbox/Sources/MetadataTable.swift:66 | root |
| fact | sealed.SecretChatIncomingDecryptedOperation.1 | MANUAL, read by hand at submodules/Postbox/Sources/PeerOperationLogTable.swift:164 | root |
| fact | sealed.SecretChatIncomingDecryptedOperation.2 | MANUAL, read by hand at submodules/Postbox/Sources/PeerOperationLogTable.swift:359 | root |
| fact | sealed.SecretChatIncomingDecryptedOperation.3 | MANUAL, read by hand at submodules/Postbox/Sources/PeerOperationLogTable.swift:361 | root |
| fact | sealed.SecretChatIncomingEncryptedOperation.1 | MANUAL, read by hand at submodules/Postbox/Sources/PeerOperationLogTable.swift:164 | root |
| fact | sealed.SecretChatIncomingEncryptedOperation.2 | MANUAL, read by hand at submodules/Postbox/Sources/PeerOperationLogTable.swift:359 | root |
| fact | sealed.SecretChatIncomingEncryptedOperation.3 | MANUAL, read by hand at submodules/Postbox/Sources/PeerOperationLogTable.swift:361 | root |
| fact | sealed.SecretChatKey.1 | MANUAL, read by hand at submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatKeychain.swift:105 | array-element |
| fact | sealed.SecretChatKeychain.1 | MANUAL, read by hand at submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatState.swift:607 | field-object |
| fact | sealed.SecretChatOutgoingOperation.1 | MANUAL, read by hand at submodules/Postbox/Sources/PeerOperationLogTable.swift:164 | root |
| fact | sealed.SecretChatOutgoingOperation.2 | MANUAL, read by hand at submodules/Postbox/Sources/PeerOperationLogTable.swift:359 | root |
| fact | sealed.SecretChatOutgoingOperation.3 | MANUAL, read by hand at submodules/Postbox/Sources/PeerOperationLogTable.swift:361 | root |
| fact | sealed.SecretChatState.1 | MANUAL, read by hand at submodules/Postbox/Sources/PreferencesEntry.swift:18 | root |
| fact | sealed.SecretFileEncryptionKey.1 | MANUAL, read by hand at submodules/TelegramCore/Sources/SyncCore/SyncCore_CloudFileMediaResource.swift:845 | field-object |
| fact | sealed.SecretFileEncryptionKey.2 | MANUAL, read by hand at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:890 | encode-codable |
| fact | sealed.SecretFileEncryptionKey.3 | MANUAL, read by hand at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaImage.swift:370 | encode-codable |
| fact | sealed.UnauthorizedAccountState.1 | MANUAL, read by hand at submodules/Postbox/Sources/MetadataTable.swift:66 | root |
| fact | user.flag.0 | verified | verified at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:16 |
| fact | user.flag.1 | verified | support at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:17 |
| fact | user.flag.2 | verified | scam at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:18 |
| fact | user.flag.3 | verified | fake at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:19 |
| fact | user.flag.4 | verified | premium at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:20 |
| fact | user.flag.5 | verified | close_friend at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:21 |
| fact | user.flag.6 | verified | require_premium at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:22 |
| fact | user.flag.7 | verified | mutual_contact at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:23 |
| fact | user.flag.8 | verified | require_stars at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:24 |
| fact | call.reason.0 | verified | missed at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:5 |
| fact | call.reason.1 | verified | disconnect at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:6 |
| fact | call.reason.2 | verified | hangup at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:7 |
| fact | call.reason.3 | verified | busy at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:8 |
| fact | action.raw.fixture_other | verified | 11 at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:561 |
| fact | action.raw.phone_call | verified | 14 at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:586 |
| fact | namespace.peer.0 | verified | cloud-user at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:53 |
| fact | namespace.peer.1 | verified | cloud-group at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:54 |
| fact | namespace.peer.2 | verified | cloud-channel at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:55 |
| fact | namespace.peer.3 | verified | secret-chat at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:56 |
| fact | namespace.peer.7 | verified | empty at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:57 |
| fact | namespace.message.0 | verified | cloud at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:6 |
| fact | namespace.message.1 | verified | local at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:7 |
| fact | namespace.message.2 | verified | secret-incoming at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:8 |
| fact | namespace.message.3 | verified | scheduled-cloud at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:9 |
| fact | namespace.message.4 | verified | scheduled-local at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:10 |
| fact | namespace.message.5 | verified | quick-reply-cloud at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:11 |
| fact | namespace.message.6 | verified | quick-reply-local at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:12 |
| fact | namespace.message.7 | verified | ephemeral-local at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:13 |
| fact | namespace.message.8 | verified | ephemeral-anchored at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:14 |
| fact | namespace.message.9 | verified | welcome-cloud at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:15 |
| fact | namespace.message.10 | verified | welcome-local at submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift:16 |
| fact | community.keys | verified | i,ah,aht,t,ph,d,ps,fl,cid,ar,dbr at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramCommunity.swift:79 |
| fact | fileattr.kind.filename | verified | 0 at submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:6 |

24638bc: 0 failed checks.

## Pin release-5.11

Commit 97eca304f8cee20fad75185bce2189cdb3e98005 (tag `release-5.11`, annotated tag object 5a9a00b3e492dc0936a762479e721ae8fa4bd9e0, peeled with `git ls-remote <repository> refs/tags/release-5.11 refs/tags/release-5.11^{}`).

Fetched files (path at this pin, SHA-256):

| file | path | sha256 |
|---|---|---|
| file | submodules/Postbox/Postbox/Coding.swift | e2dd73f6dd55ff02781dbf915f76e19baf91aa1b56911c9c24bd5f41ff9bfb8a |
| file | submodules/Postbox/Postbox/ContactTable.swift | 63f5742cf789c00aa0081a746fc53ac272569467ee1eb2c67c00b8f4a897e62c |
| file | submodules/Postbox/Postbox/Message.swift | cf0e8a48bb92c2d446842068b34a0eac9722469d77b533ba75c1f1e0a0aad322 |
| file | submodules/Postbox/Postbox/MessageHistoryTable.swift | 1f1b255f13f2d953bfc1a626e14086db8add22e737de13d17799eb1c589927bf |
| file | submodules/Postbox/Postbox/MetadataTable.swift | aa7818b86f65269ce303b04161d3de141de4ebb871355e7d20ac4f62d90a29a2 |
| file | submodules/Postbox/Postbox/Peer.swift | 48118a8bcb40b6bd1b95eb05cda01026da3c775a2eff7bd086ab8736291f76c4 |
| file | submodules/Postbox/Postbox/PeerChatStateTable.swift | 3749f2213c02021ca2d1c9d31b06026cb1b789c548b18e8e3b0f93d67050d55b |
| file | submodules/Postbox/Postbox/PeerOperationLogTable.swift | 43e7dd4a36a10e04bb7abb4203b64d5f8e992ec7f53afeacf63bc699d4cbaa97 |
| file | submodules/Postbox/Postbox/PeerTable.swift | b2f27347711db44569f6e340e77e39b8cb7938b1dba993174798351cb8ccff65 |
| file | submodules/Postbox/Postbox/Postbox.swift | e2623ba47ec981e6708bc2cf812f983a1efa365befc65374e7af5a898349a789 |
| file | submodules/Postbox/Postbox/PreferencesEntry.swift | 2029c6698855de263558e0d738d727c2f1cbab5571472127d373624f83a91cf7 |
| file | submodules/Postbox/Postbox/SqliteValueBox.swift | afc1052437f604874299188b7d791f8e63f293e187789363104145756fa627a3 |
| file | submodules/Postbox/Postbox/ValueBox.swift | 15c5adc04e095fc2254a2122969c462f4a5806ecd599c976db8b760bf92b57e9 |
| file | submodules/Postbox/Postbox/ValueBoxKey.swift | 5f954fcb738a8f9dd8e8752a296c224ef06a999c98a9bc43771a1719a33a6887 |
| file | submodules/TelegramCore/TelegramCore/Account.swift | 943592f37356e709e127c50111e2c6ece48ecf4e60a3e7206d437842852704fd |
| file | submodules/TelegramCore/TelegramCore/AccountManager.swift | d4aaab6fc573609839fd2735b61ee0efb5ce5c0cbe7898d24e2a9f4d35a61c10 |
| file | submodules/TelegramCore/TelegramCore/AccountState.swift | 3be51bcd112a63d4201243de7999dbea7ac628d623fcd3491c8bd11d8607dc0c |
| file | submodules/TelegramCore/TelegramCore/AutoremoveTimeoutMessageAttribute.swift | d3d24bfa88dddc1c3c23ee51ec7b19710a45decda0dbcc66f922cc0102d32220 |
| file | submodules/TelegramCore/TelegramCore/CloudFileMediaResource.swift | 2745e212dd5058b0d4bc82f7992084bec23f50a78b49d27d25dfde1a584dfd40 |
| file | submodules/TelegramCore/TelegramCore/EditedMessageAttribute.swift | 83086c23667b729dacca6f0cdd19954edf8539701a3b7a5a79a227bf85b33528 |
| file | submodules/TelegramCore/TelegramCore/EnqueueMessage.swift | 2c1cb35ba82e8af3715a96e0bc9418e7abbafd9384856dcf5e94afc8b2d44c16 |
| file | submodules/TelegramCore/TelegramCore/MultipartUpload.swift | 1bb8053709b0ccc53dbb51920c18338b93b9c990094d4be9def550166ba2cb71 |
| file | submodules/TelegramCore/TelegramCore/Namespaces.swift | 96dd01e7260bf467804fbfd6c20bb28e2de60025edd099adcdd2b678ddbc183a |
| file | submodules/TelegramCore/TelegramCore/ReplyMessageAttribute.swift | ec39353b27fc3bc42c56a9f287428c1d110ed1d5e968e6fc313f6b9ccf629390 |
| file | submodules/TelegramCore/TelegramCore/SecretChatIncomingDecryptedOperation.swift | 177abeb4f59fc6594387863f85e1f50e58b19ac425d79d382b7751990625421c |
| file | submodules/TelegramCore/TelegramCore/SecretChatIncomingEncryptedOperation.swift | 48bec7b4c1ecb4e0a94a2ee10a762330d3b2ea82240474e2e4719cf97c23c78b |
| file | submodules/TelegramCore/TelegramCore/SecretChatKeychain.swift | 1205235e56a76ee6e31859da450eaa169dbf00f52ea04f8fa272af80f5cc5ccb |
| file | submodules/TelegramCore/TelegramCore/SecretChatOutgoingOperation.swift | 554d5b1843b47c4d19d132433416864f0a0ffc852187c0963802f8013b77a490 |
| file | submodules/TelegramCore/TelegramCore/SecretChatState.swift | 4dfb89e71252a525803f3b647288d0906a7d1f37dead7fa0d574d3e1434492e2 |
| file | submodules/TelegramCore/TelegramCore/StoreMessage_Telegram.swift | 7c0ad1ba1883e0ea718f1589b8c5434dded92d743642da262173f836383f1f58 |
| file | submodules/TelegramCore/TelegramCore/TelegramChannel.swift | d7552a0498e4518186e96f1bdd48e966635305e9eb9f5d9a3646b49a6a903019 |
| file | submodules/TelegramCore/TelegramCore/TelegramGroup.swift | 0c8b4624c6e849b91792dfcf2ccb262003121f8e6fe3b09bb7458a2bb892a394 |
| file | submodules/TelegramCore/TelegramCore/TelegramMediaAction.swift | a222539e01c2b18514ad4a8a160774ee940f85e21de1e8cc28154ac85f31a732 |
| file | submodules/TelegramCore/TelegramCore/TelegramMediaFile.swift | e4e3ab79d588b5f1dd2b2b9a8ba5539adf7d6008f95933c0380491e2114619bc |
| file | submodules/TelegramCore/TelegramCore/TelegramMediaImage.swift | bb63aa1c8579bd897eb6220a218a31da9a53516285bdf53f95df4dd3c47b011c |
| file | submodules/TelegramCore/TelegramCore/TelegramSecretChat.swift | ec400f910a794520d931c886dfc30da48870431231fa65859b7003bd6551998b |
| file | submodules/TelegramCore/TelegramCore/TelegramUser.swift | 49b86c91c625fe10050c5513ba2f3f02b5f395c163af039c4c720e0c71d9efeb |
| file | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift | b8ef61212cca7051db4287ca660da4a54614f5d5c9b2f3f8a682fa166bdb6fae |

| check | row | verdict | evidence |
|---|---|---|---|
| member | AccountBackupDataAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:153 |
| member | AccountEnvironmentAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:85 |
| member | AccountSortOrderAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:86 |
| member | AppChangelogState | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:137 |
| member | AppConfiguration | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:138 |
| member | ApplicationSpecificBoolNotice | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:26 |
| member | ApplicationSpecificCounterNotice | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:28 |
| member | ApplicationSpecificTimestampNotice | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:29 |
| member | ApplicationSpecificVariantNotice | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:27 |
| member | ArchivedStickerPacksInfo | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:96 |
| member | AuthAccountRecord | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:24 |
| member | AuthorSignatureMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:115 |
| member | AuthorizedAccountState | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:26 |
| member | AutodownloadSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:141 |
| member | AutomaticMediaDownloadSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:23 |
| member | AutoremoveTimeoutMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:76 |
| member | BotInfo | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:51 |
| member | CacheStorageSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:101 |
| member | CachedChannelAdminRanks | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:38 |
| member | CachedChannelData | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:53 |
| member | CachedGroupData | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:52 |
| member | CachedInstantPage | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:43 |
| member | CachedLocalizationInfos | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:122 |
| member | CachedRecentPeers | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:136 |
| member | CachedResolvedByNamePeer | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:64 |
| member | CachedSecretChatData | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:113 |
| member | CachedSecureIdConfiguration | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:123 |
| member | CachedStickerPack | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:120 |
| member | CachedStickerQueryResult | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:130 |
| member | CachedThemesConfiguration | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:125 |
| member | CachedUserData | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:50 |
| member | CachedWallpaper | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:44 |
| member | CachedWallpapersConfiguration | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:124 |
| member | CallListSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:30 |
| member | ChannelMessageStateVersionAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:111 |
| member | ChannelState | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:37 |
| member | ChatArchiveSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:51 |
| member | ChatEmbeddedInterfaceState | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:16 |
| member | ChatInterfaceState | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:15 |
| member | CloudChatClearHistoryOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:87 |
| member | CloudChatRemoveChatOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:78 |
| member | CloudChatRemoveMessagesOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:75 |
| member | CloudDocumentMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:44 |
| member | CloudDocumentSizeMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:150 |
| member | CloudFileMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:36 |
| member | CloudPeerPhotoSizeMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:151 |
| member | CloudPhotoSizeMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:149 |
| member | CloudStickerPackThumbnailMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:152 |
| member | ConsumableContentMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:89 |
| member | ConsumablePersonalMentionMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:118 |
| member | ConsumePersonalMessageAction | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:119 |
| member | ContactSynchronizationSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:37 |
| member | ContactsSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:144 |
| member | ContentPrivacySettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:127 |
| member | ContentRequiresValidationMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:154 |
| member | EditedMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:62 |
| member | EmojiKeywordCollectionInfo | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:146 |
| member | EmojiKeywordItem | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:147 |
| member | EmptyMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:68 |
| member | ExperimentalSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:32 |
| member | ExperimentalUISettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:33 |
| member | FeaturedStickerPackItem | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:94 |
| member | ForwardSourceInfoAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:60 |
| member | GeneratedMediaStoreSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:24 |
| member | GlobalNotificationSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:77 |
| member | HttpReferenceMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:66 |
| member | ICloudFileResource | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:35 |
| member | InAppNotificationSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:14 |
| member | InlineBotMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:39 |
| member | InstantPagePresentationSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:40 |
| member | InstantPageStoredDetailsState | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:42 |
| member | InstantPageStoredState | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:41 |
| member | JSON | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:139 |
| member | LimitsConfiguration | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:107 |
| member | LocalFileGifMediaResource | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:19 |
| member | LocalFileMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:55 |
| member | LocalFileReferenceMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:58 |
| member | LocalFileVideoMediaResource | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:18 |
| member | LocalizationListState | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:103 |
| member | LocalizationSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:102 |
| member | LoggedOutAccountAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:84 |
| member | LoggingSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:121 |
| member | MediaAutoDownloadSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:22 |
| member | MediaInputSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:36 |
| member | MusicPlaybackSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:34 |
| member | NetworkSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:105 |
| member | NotificationInfoMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:47 |
| member | OutgoingChatContextResultMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:65 |
| member | OutgoingContentInfoMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:88 |
| member | OutgoingMessageInfoAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:59 |
| member | OutgoingScheduleInfoMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:156 |
| member | PeerGroupMessageStateVersionAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:112 |
| member | PendingReactionsMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:43 |
| member | PhotoLibraryMediaResource | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:20 |
| member | PresentationPasscodeSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:21 |
| member | PresentationThemeSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:25 |
| member | ProxySettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:104 |
| member | ReactionsMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:42 |
| member | RecentHashtagItem | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:83 |
| member | RecentMediaItem | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:81 |
| member | RecentPeerItem | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:82 |
| member | RecentSettingsSearchQueryItem | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:49 |
| member | RecentWallpaperSearchQueryItem | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:48 |
| member | RecentWebSearchQueryItem | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:47 |
| member | RegularChatState | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:38 |
| member | RemoteStorageConfiguration | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:106 |
| member | ReplyMarkupMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:63 |
| member | ReplyMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:41 |
| member | RestrictedContentMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:158 |
| member | SavedStickerItem | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:117 |
| member | SearchBotsConfiguration | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:140 |
| member | SecretChatIncomingDecryptedOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:72 |
| member | SecretChatIncomingEncryptedOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:71 |
| member | SecretChatOutgoingOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:73 |
| member | SecretChatSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:145 |
| member | SecretChatState | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:70 |
| member | SecretFileMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:74 |
| member | SecureFileMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:129 |
| member | SendScheduledMessageImmediatelyAction | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:159 |
| member | SourceReferenceMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:61 |
| member | StickerPackCollectionInfo | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:56 |
| member | StickerPackItem | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:57 |
| member | StickerSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:39 |
| member | SuggestedLocalizationEntry | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:109 |
| member | SynchronizeAppLogEventsOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:135 |
| member | SynchronizeChatInputStateOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:97 |
| member | SynchronizeConsumeMessageContentsOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:80 |
| member | SynchronizeEmojiKeywordsOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:148 |
| member | SynchronizeGroupedPeersOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:126 |
| member | SynchronizeInstalledStickerPacksOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:93 |
| member | SynchronizeLocalizationUpdatesOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:110 |
| member | SynchronizeMarkAllUnseenPersonalMessagesOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:134 |
| member | SynchronizeMarkFeaturedStickerPacksAsSeenOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:95 |
| member | SynchronizePinnedChatsOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:79 |
| member | SynchronizeRecentlyUsedMediaOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:100 |
| member | SynchronizeSavedGifsOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:98 |
| member | SynchronizeSavedStickersOperation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:99 |
| member | TelegramChannel | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:29 |
| member | TelegramDeviceContactImportedData | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:128 |
| member | TelegramGroup | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:28 |
| member | TelegramMediaAction | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:48 |
| member | TelegramMediaContact | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:32 |
| member | TelegramMediaExpiredContent | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:116 |
| member | TelegramMediaFile | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:34 |
| member | TelegramMediaFileAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:35 |
| member | TelegramMediaGame | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:90 |
| member | TelegramMediaImage | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:30 |
| member | TelegramMediaImageRepresentation | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:31 |
| member | TelegramMediaInvoice | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:91 |
| member | TelegramMediaMap | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:33 |
| member | TelegramMediaPoll | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:142 |
| member | TelegramMediaUnsupported | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:143 |
| member | TelegramMediaWebFile | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:92 |
| member | TelegramMediaWebpage | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:45 |
| member | TelegramPeerNotificationSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:49 |
| member | TelegramSecretChat | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:69 |
| member | TelegramTheme | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:132 |
| member | TelegramUser | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:27 |
| member | TelegramUserPresence | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:54 |
| member | TelegramWallpaper | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:131 |
| member | TemporaryTwoStepPasswordToken | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:114 |
| member | TextEntitiesMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:40 |
| member | ThemeSettings | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:133 |
| member | UnauthorizedAccountState | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:25 |
| member | UpdateMessageReactionsAction | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:157 |
| member | VideoLibraryMediaResource | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:17 |
| member | ViewCountMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:46 |
| member | VoiceCallSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:31 |
| member | VoipConfiguration | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:108 |
| member | VoipDerivedState | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:50 |
| member | WasScheduledMessageAttribute | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:155 |
| member | WatchPresetSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:45 |
| member | WebFileReferenceMediaResource | verified | submodules/TelegramCore/TelegramCore/AccountManager.swift:67 |
| member | WebSearchSettings | verified | submodules/TelegramUI/TelegramUI/DeclareEncodables.swift:46 |
| key | TelegramUser i | verified | int64 submodules/TelegramCore/TelegramCore/TelegramUser.swift:114 |
| key | TelegramUser fn | verified | string submodules/TelegramCore/TelegramCore/TelegramUser.swift:128 |
| key | TelegramUser ln | verified | string submodules/TelegramCore/TelegramCore/TelegramUser.swift:129 |
| key | TelegramUser un | verified | string submodules/TelegramCore/TelegramCore/TelegramUser.swift:131 |
| key | TelegramUser p | verified | string submodules/TelegramCore/TelegramCore/TelegramUser.swift:132 |
| key | TelegramUser fl | verified | int32 submodules/TelegramCore/TelegramCore/TelegramUser.swift:144 |
| key | TelegramUser bi | verified | object submodules/TelegramCore/TelegramCore/TelegramUser.swift:136 |
| key | TelegramUser ah | verified | int64 submodules/TelegramCore/TelegramCore/TelegramUser.swift:116 |
| key | TelegramGroup i | verified | int64 submodules/TelegramCore/TelegramCore/TelegramGroup.swift:114 |
| key | TelegramGroup t | verified | string submodules/TelegramCore/TelegramCore/TelegramGroup.swift:115 |
| key | TelegramGroup pc | verified | int32 submodules/TelegramCore/TelegramCore/TelegramGroup.swift:117 |
| key | TelegramGroup m | verified | int32 submodules/TelegramCore/TelegramCore/TelegramGroup.swift:125 |
| key | TelegramGroup d | verified | int32 submodules/TelegramCore/TelegramCore/TelegramGroup.swift:135 |
| key | TelegramChannel i | verified | int64 submodules/TelegramCore/TelegramCore/TelegramChannel.swift:192 |
| key | TelegramChannel t | verified | string submodules/TelegramCore/TelegramCore/TelegramChannel.swift:204 |
| key | TelegramChannel un | verified | string submodules/TelegramCore/TelegramCore/TelegramChannel.swift:205 |
| key | TelegramChannel d | verified | int32 submodules/TelegramCore/TelegramCore/TelegramChannel.swift:207 |
| key | TelegramChannel ps | verified | int32 submodules/TelegramCore/TelegramCore/TelegramChannel.swift:209 |
| key | TelegramChannel fl | verified | int32 submodules/TelegramCore/TelegramCore/TelegramChannel.swift:211 |
| key | TelegramSecretChat i | verified | int64 submodules/TelegramCore/TelegramCore/TelegramSecretChat.swift:37 |
| key | TelegramSecretChat r | verified | int64 submodules/TelegramCore/TelegramCore/TelegramSecretChat.swift:38 |
| key | TelegramSecretChat d | verified | int32 submodules/TelegramCore/TelegramCore/TelegramSecretChat.swift:41 |
| key | TelegramSecretChat o | verified | int32 submodules/TelegramCore/TelegramCore/TelegramSecretChat.swift:42 |
| key | TelegramSecretChat s | verified | int32 submodules/TelegramCore/TelegramCore/TelegramSecretChat.swift:43 |
| key | TelegramSecretChat at | verified | int32 submodules/TelegramCore/TelegramCore/TelegramSecretChat.swift:45 |
| key | TelegramSecretChat h | verified | int64 submodules/TelegramCore/TelegramCore/TelegramSecretChat.swift:40 |
| key | TelegramMediaAction _rawValue | verified | int32 submodules/TelegramCore/TelegramCore/TelegramMediaAction.swift:57 |
| key | TelegramMediaAction i | verified | int64 submodules/TelegramCore/TelegramCore/TelegramMediaAction.swift:90 |
| key | TelegramMediaAction dr | verified | int32 submodules/TelegramCore/TelegramCore/TelegramMediaAction.swift:87 |
| key | TelegramMediaAction d | verified | int32 submodules/TelegramCore/TelegramCore/TelegramMediaAction.swift:90 |
| key | TelegramMediaAction vc | verified | - absent |
| key | TelegramMediaFile mt | verified | string submodules/TelegramCore/TelegramCore/TelegramMediaFile.swift:293 |
| key | TelegramMediaFile s64 | verified | - absent |
| key | TelegramMediaFile s | verified | int32 submodules/TelegramCore/TelegramCore/TelegramMediaFile.swift:294 |
| key | TelegramMediaFile at | verified | objectarray submodules/TelegramCore/TelegramCore/TelegramMediaFile.swift:299 |
| key | TelegramMediaFileAttribute t | verified | int32 submodules/TelegramCore/TelegramCore/TelegramMediaFile.swift:130 |
| key | TelegramMediaFileAttribute fn | verified | string submodules/TelegramCore/TelegramCore/TelegramMediaFile.swift:133 |
| key | EditedMessageAttribute d | verified | int32 submodules/TelegramCore/TelegramCore/EditedMessageAttribute.swift:18 |
| key | EditedMessageAttribute h | verified | int32 submodules/TelegramCore/TelegramCore/EditedMessageAttribute.swift:19 |
| key | ReplyMessageAttribute i | verified | int64 submodules/TelegramCore/TelegramCore/ReplyMessageAttribute.swift:20 |
| key | ReplyMessageAttribute p | verified | int64 submodules/TelegramCore/TelegramCore/ReplyMessageAttribute.swift:21 |
| key | AutoremoveTimeoutMessageAttribute t | verified | int32 submodules/TelegramCore/TelegramCore/AutoremoveTimeoutMessageAttribute.swift:28 |
| key | AutoremoveTimeoutMessageAttribute c | verified | int32 submodules/TelegramCore/TelegramCore/AutoremoveTimeoutMessageAttribute.swift:29 |
| key | TelegramCommunity i | verified | - absent |
| key | TelegramCommunity ah | verified | - absent |
| key | TelegramCommunity aht | verified | - absent |
| key | TelegramCommunity t | verified | - absent |
| key | TelegramCommunity ph | verified | - absent |
| key | TelegramCommunity d | verified | - absent |
| key | TelegramCommunity ps | verified | - absent |
| key | TelegramCommunity fl | verified | - absent |
| key | TelegramCommunity cid | verified | - absent |
| key | TelegramCommunity ar | verified | - absent |
| key | TelegramCommunity dbr | verified | - absent |
| fact | table.compact.t0 | verified | rowid at submodules/Postbox/Postbox/MetadataTable.swift:14 |
| fact | table.compact.t2 | verified | rowid at submodules/Postbox/Postbox/PeerTable.swift:5 |
| fact | table.compact.t7 | verified | rowid at submodules/Postbox/Postbox/MessageHistoryTable.swift:61 |
| fact | table.compact.t16 | verified | without-rowid at submodules/Postbox/Postbox/ContactTable.swift:5 |
| fact | postbox.version | verified | 25 at submodules/Postbox/Postbox/Postbox.swift:973 |
| fact | entry.layout | verified | type,stable_id,stable_version,data_flags,globally_unique_id,global_tags,grouping_key,group_stable_id,local_tags,flags,tags,forward,author,text,attributes,media,media_refs at submodules/Postbox/Postbox/MessageHistoryTable.swift:1952 |

release-5.11: 0 failed checks.

## Pin release-7.3.1

Commit 42a48b83602fecc6ba2d2173d14b4f0116404b30 (tag `release-7.3.1`, annotated tag object a9198e2ab4dd802e6ef2e990b3f51968104e6f24, peeled with `git ls-remote <repository> refs/tags/release-7.3.1 refs/tags/release-7.3.1^{}`).

Fetched files (path at this pin, SHA-256):

| file | path | sha256 |
|---|---|---|
| file | Telegram/NotificationService/Sources/Sync.swift | b9f60cf36f2945732d9cbfe96c4b3216a5d26161a38f7e160e0913eeb03e26f0 |
| file | submodules/Postbox/Sources/Coding.swift | 0ea95e9a11f88d87feabdc5effb2bc47fb72676ae7a160eb54415581fd09d985 |
| file | submodules/Postbox/Sources/ContactTable.swift | 29a83eb108e59ae7a566a5c3a72ebe4447fa3ee1f06f305d173270c63061a778 |
| file | submodules/Postbox/Sources/Message.swift | 572bf6981c7e98772f0427bdd7205f037916c4bb09b17b40bb9384cf85038a1d |
| file | submodules/Postbox/Sources/MessageHistoryTable.swift | d25e874e428e2714930880bfcb84d266fe0986f999cd7e37385ddbc94a2caa72 |
| file | submodules/Postbox/Sources/MetadataTable.swift | aa7818b86f65269ce303b04161d3de141de4ebb871355e7d20ac4f62d90a29a2 |
| file | submodules/Postbox/Sources/Peer.swift | 5f528ad0a3db2394f27d19baa506b7d406b7632e5ff1efc5466f8647f14259ee |
| file | submodules/Postbox/Sources/PeerChatStateTable.swift | 3749f2213c02021ca2d1c9d31b06026cb1b789c548b18e8e3b0f93d67050d55b |
| file | submodules/Postbox/Sources/PeerOperationLogTable.swift | 43e7dd4a36a10e04bb7abb4203b64d5f8e992ec7f53afeacf63bc699d4cbaa97 |
| file | submodules/Postbox/Sources/PeerTable.swift | 30d1df8120496de79987fd2e340778442a95739d0062b5ad7d2425fcc32055a2 |
| file | submodules/Postbox/Sources/Postbox.swift | a6ffda2969850fd319805586250351f35b7b7212bdf44b963312707c78429e33 |
| file | submodules/Postbox/Sources/PreferencesEntry.swift | 2029c6698855de263558e0d738d727c2f1cbab5571472127d373624f83a91cf7 |
| file | submodules/Postbox/Sources/SqliteValueBox.swift | 3b6aee777a1e9da06ceedc86b892aa022575ffed25896dbbda131086ff4cf17a |
| file | submodules/Postbox/Sources/ValueBox.swift | 0ff60b79be46fa8cc30d9f6dd63e7aff9c6d6258b0efb06c3867ccd81f53e291 |
| file | submodules/Postbox/Sources/ValueBoxKey.swift | 2a3bcc0a6051a369837f04602ac46714a849de6155b86d70dc449988272ed91f |
| file | submodules/SyncCore/Sources/AuthorizedAccountState.swift | bbcf6a503c0929c7480ab5915af2c46ff95947177227c79b210666bf3a135494 |
| file | submodules/SyncCore/Sources/AutoremoveTimeoutMessageAttribute.swift | 9e9e3a3c3dac0072ed87fd82b489f17d54a27fe33dd94a8cd2bc2faa45e2f93d |
| file | submodules/SyncCore/Sources/CloudFileMediaResource.swift | be4b17e7a21db1fe25c5db2965ca56b43ac074d442f07c96c49d89d6d8d9f307 |
| file | submodules/SyncCore/Sources/EditedMessageAttribute.swift | 7b143a0e0609a38b67feaba34a71f4e3f0216c585564bd22cc35b8e3d06cb380 |
| file | submodules/SyncCore/Sources/Namespaces.swift | 613917b75c167456d320e9bd6218c3b8025e2b0346c513fbbb2eadb9f2e53ab2 |
| file | submodules/SyncCore/Sources/ReplyMessageAttribute.swift | a6624c9995e59e8f9241ba6172765ed60436e973063149a394b49c3c5388513a |
| file | submodules/SyncCore/Sources/SecretChatIncomingDecryptedOperation.swift | 207c847d64ff9eeef2064f53852540b6bc7a203731fcad23a9431156153f3ea6 |
| file | submodules/SyncCore/Sources/SecretChatIncomingEncryptedOperation.swift | ab4a0aa2294d84c43b219d84d0340b41a9536454e4e9b8572ae2fadfe280a7a0 |
| file | submodules/SyncCore/Sources/SecretChatKeychain.swift | 8154e31d352dcc34dcdf47d2463812893864eccb8d0d667c1f91167f670c3f7d |
| file | submodules/SyncCore/Sources/SecretChatOutgoingOperation.swift | 78c924018d1ee819a8a9f7fa82fa25d51e737563573e849488dcbce2a13f431a |
| file | submodules/SyncCore/Sources/SecretChatState.swift | 6deaff1fd0e437bf71610a91ebd87385cce21a7ccb4b89d74eaff9e219863f64 |
| file | submodules/SyncCore/Sources/SecretFileEncryptionKey.swift | 8ab436e6489a3768cd918ac5f22937941cdd8885ee09e908345aff9b2bb6b3a7 |
| file | submodules/SyncCore/Sources/TelegramChannel.swift | 492dca9cc19664f2f14fbd080a1cfe59634badd14c063b29ee3a367e60a21799 |
| file | submodules/SyncCore/Sources/TelegramGroup.swift | fc50c3d1f247d4d4c65f6e8e7e805c020376f754c26643f5a625f77f8174fda0 |
| file | submodules/SyncCore/Sources/TelegramMediaAction.swift | 5605873ea7aaa2e5b15f7c488b37aae8ac507657629422b7cfd39fce7c6d46a2 |
| file | submodules/SyncCore/Sources/TelegramMediaFile.swift | 6c0a6013482c10e057cc015e68785341a0aea81ec7653ebec62aa49a368e6d14 |
| file | submodules/SyncCore/Sources/TelegramMediaImage.swift | 9548668bc6b56b2c88f1a39f00dce433b3664ec3f42a2d41ac263f897964d080 |
| file | submodules/SyncCore/Sources/TelegramSecretChat.swift | 177641e0994937f4c1ed836d6424bb24e17d042f187b5e4ece59fae1079a7aae |
| file | submodules/SyncCore/Sources/TelegramUser.swift | a49f80816098087ebf12a0de762b350ffb967a9844bff794bddc42f0cef8df75 |
| file | submodules/SyncCore/Sources/UnauthorizedAccountState.swift | d71d7e7ab3e4f3cc523a46bec47180899133025602b736932fe01cd0c156a6e2 |
| file | submodules/TelegramCore/Sources/AccountManager.swift | aa7ac1cd25b9dc1f40827caffa7226c91444b1d51dc43fabb25aef67d7eba00b |
| file | submodules/TelegramCore/Sources/EnqueueMessage.swift | c5bc95ca7c7bc6d29272bb0739b22479bf0043be4c7f6e9eeeaafd4c29e8f684 |
| file | submodules/TelegramCore/Sources/StoreMessage_Telegram.swift | 7f203cdb6dcd2b81e9b5664a74d1acc72447d42aace45378697eee33620370b1 |
| file | submodules/TelegramUI/Sources/DeclareEncodables.swift | a44366330c0dbc12d7c488f49d2040f88fae30a06cedbed22bed4083d8e8926d |

| check | row | verdict | evidence |
|---|---|---|---|
| member | AccountBackupDataAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:146 |
| member | AccountEnvironmentAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:78 |
| member | AccountSortOrderAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:79 |
| member | AppChangelogState | verified | submodules/TelegramCore/Sources/AccountManager.swift:130 |
| member | AppConfiguration | verified | submodules/TelegramCore/Sources/AccountManager.swift:131 |
| member | ApplicationSpecificBoolNotice | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:29 |
| member | ApplicationSpecificCounterNotice | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:31 |
| member | ApplicationSpecificTimestampNotice | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:32 |
| member | ApplicationSpecificVariantNotice | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:30 |
| member | ArchivedStickerPacksInfo | verified | submodules/TelegramCore/Sources/AccountManager.swift:89 |
| member | AuthAccountRecord | verified | submodules/TelegramCore/Sources/AccountManager.swift:15 |
| member | AuthorSignatureMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:108 |
| member | AuthorizedAccountState | verified | submodules/TelegramCore/Sources/AccountManager.swift:17 |
| member | AutodownloadSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:134 |
| member | AutomaticMediaDownloadSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:26 |
| member | AutoremoveTimeoutMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:69 |
| member | BotInfo | verified | submodules/TelegramCore/Sources/AccountManager.swift:44 |
| member | CacheStorageSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:94 |
| member | CachedChannelAdminRanks | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:41 |
| member | CachedChannelData | verified | submodules/TelegramCore/Sources/AccountManager.swift:46 |
| member | CachedChatContextResult | verified | submodules/TelegramCore/Sources/AccountManager.swift:164 |
| member | CachedGeocode | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:58 |
| member | CachedGroupData | verified | submodules/TelegramCore/Sources/AccountManager.swift:45 |
| member | CachedInstantPage | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:46 |
| member | CachedLocalizationInfos | verified | submodules/TelegramCore/Sources/AccountManager.swift:115 |
| member | CachedPollOptionResult | verified | submodules/TelegramCore/Sources/AccountManager.swift:156 |
| member | CachedRecentPeers | verified | submodules/TelegramCore/Sources/AccountManager.swift:129 |
| member | CachedResolvedByNamePeer | verified | submodules/TelegramCore/Sources/AccountManager.swift:57 |
| member | CachedSecretChatData | verified | submodules/TelegramCore/Sources/AccountManager.swift:106 |
| member | CachedSecureIdConfiguration | verified | submodules/TelegramCore/Sources/AccountManager.swift:116 |
| member | CachedStickerPack | verified | submodules/TelegramCore/Sources/AccountManager.swift:113 |
| member | CachedStickerQueryResult | verified | submodules/TelegramCore/Sources/AccountManager.swift:123 |
| member | CachedThemesConfiguration | verified | submodules/TelegramCore/Sources/AccountManager.swift:118 |
| member | CachedUserData | verified | submodules/TelegramCore/Sources/AccountManager.swift:43 |
| member | CachedWallpaper | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:47 |
| member | CachedWallpapersConfiguration | verified | submodules/TelegramCore/Sources/AccountManager.swift:117 |
| member | CallListSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:33 |
| member | ChannelMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:104 |
| member | ChannelState | verified | submodules/TelegramCore/Sources/AccountManager.swift:28 |
| member | ChatArchiveSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:54 |
| member | ChatEmbeddedInterfaceState | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:19 |
| member | ChatInterfaceState | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:18 |
| member | ChatListFilterSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:59 |
| member | ChatListFiltersFeaturedState | verified | submodules/TelegramCore/Sources/AccountManager.swift:160 |
| member | ChatListFiltersState | verified | submodules/TelegramCore/Sources/AccountManager.swift:157 |
| member | CloudChatClearHistoryOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:80 |
| member | CloudChatRemoveChatOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:71 |
| member | CloudChatRemoveMessagesOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:68 |
| member | CloudDocumentMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:36 |
| member | CloudDocumentSizeMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:143 |
| member | CloudFileMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:27 |
| member | CloudPeerPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:144 |
| member | CloudPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:142 |
| member | CloudStickerPackThumbnailMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:145 |
| member | ConsumableContentMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:82 |
| member | ConsumablePersonalMentionMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:111 |
| member | ConsumePersonalMessageAction | verified | submodules/TelegramCore/Sources/AccountManager.swift:112 |
| member | ContactSynchronizationSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:40 |
| member | ContactsSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:137 |
| member | ContentPrivacySettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:120 |
| member | ContentRequiresValidationMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:147 |
| member | CountriesList | verified | submodules/TelegramCore/Sources/AccountManager.swift:169 |
| member | Country | verified | submodules/TelegramCore/Sources/AccountManager.swift:167 |
| member | Country.CountryCode | verified | submodules/TelegramCore/Sources/AccountManager.swift:168 |
| member | EditedMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:55 |
| member | EmbeddedMediaStickersMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:154 |
| member | EmojiKeywordCollectionInfo | verified | submodules/TelegramCore/Sources/AccountManager.swift:139 |
| member | EmojiKeywordItem | verified | submodules/TelegramCore/Sources/AccountManager.swift:140 |
| member | EmojiSearchQueryMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:171 |
| member | EmptyMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:61 |
| member | ExperimentalSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:35 |
| member | ExperimentalUISettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:36 |
| member | FeaturedStickerPackItem | verified | submodules/TelegramCore/Sources/AccountManager.swift:87 |
| member | ForwardCountMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:39 |
| member | ForwardSourceInfoAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:53 |
| member | GeneratedMediaStoreSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:27 |
| member | GlobalNotificationSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:70 |
| member | HttpReferenceMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:59 |
| member | ICloudFileResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:38 |
| member | InAppNotificationSettings | verified | Telegram/NotificationService/Sources/Sync.swift:15 |
| member | InlineBotMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:30 |
| member | InstantPagePresentationSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:43 |
| member | InstantPageStoredDetailsState | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:45 |
| member | InstantPageStoredState | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:44 |
| member | IntentsSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:57 |
| member | JSON | verified | submodules/TelegramCore/Sources/AccountManager.swift:132 |
| member | LimitsConfiguration | verified | submodules/TelegramCore/Sources/AccountManager.swift:100 |
| member | LocalFileGifMediaResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:22 |
| member | LocalFileMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:48 |
| member | LocalFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:51 |
| member | LocalFileVideoMediaResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:21 |
| member | LocalizationListState | verified | submodules/TelegramCore/Sources/AccountManager.swift:96 |
| member | LocalizationSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:95 |
| member | LoggedOutAccountAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:77 |
| member | LoggingSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:114 |
| member | MediaAutoDownloadSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:25 |
| member | MediaInputSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:39 |
| member | MediaPlaybackStoredState | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:55 |
| member | MusicPlaybackSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:37 |
| member | NetworkSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:98 |
| member | NotificationInfoMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:40 |
| member | OutgoingChatContextResultMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:58 |
| member | OutgoingContentInfoMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:81 |
| member | OutgoingMessageInfoAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:52 |
| member | OutgoingScheduleInfoMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:149 |
| member | PeerAccessRestrictionInfo | verified | submodules/TelegramCore/Sources/AccountManager.swift:165 |
| member | PeerGroupMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:105 |
| member | PeersNearbyState | verified | submodules/TelegramCore/Sources/AccountManager.swift:158 |
| member | PendingReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:35 |
| member | PhotoLibraryMediaResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:23 |
| member | PresentationPasscodeSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:24 |
| member | PresentationThemeSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:28 |
| member | PromoChatListItem | verified | submodules/TelegramCore/Sources/AccountManager.swift:162 |
| member | ProxySettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:97 |
| member | ReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:34 |
| member | RecentHashtagItem | verified | submodules/TelegramCore/Sources/AccountManager.swift:76 |
| member | RecentMediaItem | verified | submodules/TelegramCore/Sources/AccountManager.swift:74 |
| member | RecentPeerItem | verified | submodules/TelegramCore/Sources/AccountManager.swift:75 |
| member | RecentSettingsSearchQueryItem | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:52 |
| member | RecentWallpaperSearchQueryItem | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:51 |
| member | RecentWebSearchQueryItem | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:50 |
| member | RegularChatState | verified | submodules/TelegramCore/Sources/AccountManager.swift:29 |
| member | RemoteStorageConfiguration | verified | submodules/TelegramCore/Sources/AccountManager.swift:99 |
| member | ReplyMarkupMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:56 |
| member | ReplyMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:32 |
| member | ReplyThreadMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:33 |
| member | RestrictedContentMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:151 |
| member | SavedStickerItem | verified | submodules/TelegramCore/Sources/AccountManager.swift:110 |
| member | SearchBotsConfiguration | verified | submodules/TelegramCore/Sources/AccountManager.swift:133 |
| member | SecretChatIncomingDecryptedOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:65 |
| member | SecretChatIncomingEncryptedOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:64 |
| member | SecretChatOutgoingOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:66 |
| member | SecretChatSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:138 |
| member | SecretChatState | verified | submodules/TelegramCore/Sources/AccountManager.swift:63 |
| member | SecretFileMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:67 |
| member | SecureFileMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:122 |
| member | SendScheduledMessageImmediatelyAction | verified | submodules/TelegramCore/Sources/AccountManager.swift:152 |
| member | SourceReferenceMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:54 |
| member | StickerPackCollectionInfo | verified | submodules/TelegramCore/Sources/AccountManager.swift:49 |
| member | StickerPackItem | verified | submodules/TelegramCore/Sources/AccountManager.swift:50 |
| member | StickerSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:42 |
| member | SuggestedLocalizationEntry | verified | submodules/TelegramCore/Sources/AccountManager.swift:102 |
| member | SynchronizeAppLogEventsOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:128 |
| member | SynchronizeChatInputStateOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:90 |
| member | SynchronizeChatListFiltersOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:161 |
| member | SynchronizeConsumeMessageContentsOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:73 |
| member | SynchronizeEmojiKeywordsOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:141 |
| member | SynchronizeGroupedPeersOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:119 |
| member | SynchronizeInstalledStickerPacksOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:86 |
| member | SynchronizeLocalizationUpdatesOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:103 |
| member | SynchronizeMarkAllUnseenPersonalMessagesOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:127 |
| member | SynchronizeMarkFeaturedStickerPacksAsSeenOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:88 |
| member | SynchronizePinnedChatsOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:72 |
| member | SynchronizeRecentlyUsedMediaOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:93 |
| member | SynchronizeSavedGifsOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:91 |
| member | SynchronizeSavedStickersOperation | verified | submodules/TelegramCore/Sources/AccountManager.swift:92 |
| member | TelegramChannel | verified | Telegram/NotificationService/Sources/Sync.swift:16 |
| member | TelegramDeviceContactImportedData | verified | submodules/TelegramCore/Sources/AccountManager.swift:121 |
| member | TelegramGroup | verified | submodules/TelegramCore/Sources/AccountManager.swift:19 |
| member | TelegramMediaAction | verified | submodules/TelegramCore/Sources/AccountManager.swift:41 |
| member | TelegramMediaContact | verified | submodules/TelegramCore/Sources/AccountManager.swift:23 |
| member | TelegramMediaDice | verified | submodules/TelegramCore/Sources/AccountManager.swift:159 |
| member | TelegramMediaExpiredContent | verified | submodules/TelegramCore/Sources/AccountManager.swift:109 |
| member | TelegramMediaFile | verified | submodules/TelegramCore/Sources/AccountManager.swift:25 |
| member | TelegramMediaFile.VideoThumbnail | verified | submodules/TelegramCore/Sources/AccountManager.swift:163 |
| member | TelegramMediaFileAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:26 |
| member | TelegramMediaGame | verified | submodules/TelegramCore/Sources/AccountManager.swift:83 |
| member | TelegramMediaImage | verified | submodules/TelegramCore/Sources/AccountManager.swift:21 |
| member | TelegramMediaImage.VideoRepresentation | verified | submodules/TelegramCore/Sources/AccountManager.swift:166 |
| member | TelegramMediaImageRepresentation | verified | submodules/TelegramCore/Sources/AccountManager.swift:22 |
| member | TelegramMediaInvoice | verified | submodules/TelegramCore/Sources/AccountManager.swift:84 |
| member | TelegramMediaMap | verified | submodules/TelegramCore/Sources/AccountManager.swift:24 |
| member | TelegramMediaPoll | verified | submodules/TelegramCore/Sources/AccountManager.swift:135 |
| member | TelegramMediaUnsupported | verified | submodules/TelegramCore/Sources/AccountManager.swift:136 |
| member | TelegramMediaWebFile | verified | submodules/TelegramCore/Sources/AccountManager.swift:85 |
| member | TelegramMediaWebpage | verified | submodules/TelegramCore/Sources/AccountManager.swift:37 |
| member | TelegramMediaWebpageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:155 |
| member | TelegramPeerNotificationSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:42 |
| member | TelegramSecretChat | verified | submodules/TelegramCore/Sources/AccountManager.swift:62 |
| member | TelegramTheme | verified | submodules/TelegramCore/Sources/AccountManager.swift:125 |
| member | TelegramUser | verified | submodules/TelegramCore/Sources/AccountManager.swift:18 |
| member | TelegramUserPresence | verified | submodules/TelegramCore/Sources/AccountManager.swift:47 |
| member | TelegramWallpaper | verified | submodules/TelegramCore/Sources/AccountManager.swift:124 |
| member | TemporaryTwoStepPasswordToken | verified | submodules/TelegramCore/Sources/AccountManager.swift:107 |
| member | TextEntitiesMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:31 |
| member | ThemeSettings | verified | submodules/TelegramCore/Sources/AccountManager.swift:126 |
| member | UnauthorizedAccountState | verified | submodules/TelegramCore/Sources/AccountManager.swift:16 |
| member | UpdateMessageReactionsAction | verified | submodules/TelegramCore/Sources/AccountManager.swift:150 |
| member | ValidationMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:170 |
| member | VideoLibraryMediaResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:20 |
| member | ViewCountMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:38 |
| member | VoiceCallSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:34 |
| member | VoipConfiguration | verified | submodules/TelegramCore/Sources/AccountManager.swift:101 |
| member | VoipDerivedState | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:53 |
| member | WalletCollection | verified | submodules/TelegramCore/Sources/AccountManager.swift:153 |
| member | WasScheduledMessageAttribute | verified | submodules/TelegramCore/Sources/AccountManager.swift:148 |
| member | WatchPresetSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:48 |
| member | WebBrowserSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:56 |
| member | WebFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/AccountManager.swift:60 |
| member | WebSearchSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:49 |
| member | WidgetSettings | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:60 |
| hash | AccountBackupDataAttribute | verified | 0xcffb6b77 submodules/TelegramCore/Sources/AccountManager.swift:146@release-7.3.1 |
| hash | AccountEnvironmentAttribute | verified | 0x2f7c6289 submodules/TelegramCore/Sources/AccountManager.swift:78@release-7.3.1 |
| hash | AccountSortOrderAttribute | verified | 0x04abea85 submodules/TelegramCore/Sources/AccountManager.swift:79@release-7.3.1 |
| hash | AppChangelogState | verified | 0xf0eaa21e submodules/TelegramCore/Sources/AccountManager.swift:130@release-7.3.1 |
| hash | AppConfiguration | verified | 0x77eafdc0 submodules/TelegramCore/Sources/AccountManager.swift:131@release-7.3.1 |
| hash | ApplicationSpecificBoolNotice | verified | 0x70ff72d5 submodules/TelegramUI/Sources/DeclareEncodables.swift:29@release-7.3.1 |
| hash | ApplicationSpecificCounterNotice | verified | 0x502facaf submodules/TelegramUI/Sources/DeclareEncodables.swift:31@release-7.3.1 |
| hash | ApplicationSpecificTimestampNotice | verified | 0x195246ca submodules/TelegramUI/Sources/DeclareEncodables.swift:32@release-7.3.1 |
| hash | ApplicationSpecificVariantNotice | verified | 0x440846c9 submodules/TelegramUI/Sources/DeclareEncodables.swift:30@release-7.3.1 |
| hash | ArchivedStickerPacksInfo | verified | 0x80628abc submodules/TelegramCore/Sources/AccountManager.swift:89@release-7.3.1 |
| hash | AuthAccountRecord | verified | 0xd1de9d14 submodules/TelegramCore/Sources/AccountManager.swift:15@release-7.3.1 |
| hash | AutodownloadSettings | verified | 0x0a023263 submodules/TelegramCore/Sources/AccountManager.swift:134@release-7.3.1 |
| hash | AutomaticMediaDownloadSettings | verified | 0xd15a9ad3 submodules/TelegramUI/Sources/DeclareEncodables.swift:26@release-7.3.1 |
| hash | CacheStorageSettings | verified | 0x9b0f8fd6 submodules/TelegramCore/Sources/AccountManager.swift:94@release-7.3.1 |
| hash | CachedChannelAdminRanks | verified | 0xba57a022 submodules/TelegramUI/Sources/DeclareEncodables.swift:41@release-7.3.1 |
| hash | CachedChatContextResult | verified | 0x9a0affc9 submodules/TelegramCore/Sources/AccountManager.swift:164@release-7.3.1 |
| hash | CachedGeocode | verified | 0x6e5558bd submodules/TelegramUI/Sources/DeclareEncodables.swift:58@release-7.3.1 |
| hash | CachedInstantPage | verified | 0xb7a482e9 submodules/TelegramUI/Sources/DeclareEncodables.swift:46@release-7.3.1 |
| hash | CachedLocalizationInfos | verified | 0x83bedf0b submodules/TelegramCore/Sources/AccountManager.swift:115@release-7.3.1 |
| hash | CachedPollOptionResult | verified | 0x98e70116 submodules/TelegramCore/Sources/AccountManager.swift:156@release-7.3.1 |
| hash | CachedRecentPeers | verified | 0xbcc6a968 submodules/TelegramCore/Sources/AccountManager.swift:129@release-7.3.1 |
| hash | CachedResolvedByNamePeer | verified | 0xcef7e7c6 submodules/TelegramCore/Sources/AccountManager.swift:57@release-7.3.1 |
| hash | CachedSecureIdConfiguration | verified | 0x9a84a038 submodules/TelegramCore/Sources/AccountManager.swift:116@release-7.3.1 |
| hash | CachedStickerPack | verified | 0x528a8357 submodules/TelegramCore/Sources/AccountManager.swift:113@release-7.3.1 |
| hash | CachedStickerQueryResult | verified | 0xe61646f3 submodules/TelegramCore/Sources/AccountManager.swift:123@release-7.3.1 |
| hash | CachedThemesConfiguration | verified | 0x96e8ff11 submodules/TelegramCore/Sources/AccountManager.swift:118@release-7.3.1 |
| hash | CachedWallpaper | verified | 0xf0b142c8 submodules/TelegramUI/Sources/DeclareEncodables.swift:47@release-7.3.1 |
| hash | CachedWallpapersConfiguration | verified | 0x5000dd3b submodules/TelegramCore/Sources/AccountManager.swift:117@release-7.3.1 |
| hash | CallListSettings | verified | 0x0e0a2eea submodules/TelegramUI/Sources/DeclareEncodables.swift:33@release-7.3.1 |
| hash | ChatArchiveSettings | verified | 0xb19abdab submodules/TelegramUI/Sources/DeclareEncodables.swift:54@release-7.3.1 |
| hash | ChatEmbeddedInterfaceState | verified | 0xfe4a17fd submodules/TelegramUI/Sources/DeclareEncodables.swift:19@release-7.3.1 |
| hash | ChatInterfaceState | verified | 0x1d9c87ec submodules/TelegramUI/Sources/DeclareEncodables.swift:18@release-7.3.1 |
| hash | ChatListFilterSettings | verified | 0xdd126ee0 submodules/TelegramUI/Sources/DeclareEncodables.swift:59@release-7.3.1 |
| hash | ChatListFiltersFeaturedState | verified | 0x9a998bc1 submodules/TelegramCore/Sources/AccountManager.swift:160@release-7.3.1 |
| hash | ChatListFiltersState | verified | 0xa2aa7143 submodules/TelegramCore/Sources/AccountManager.swift:157@release-7.3.1 |
| hash | ContactSynchronizationSettings | verified | 0x052bf092 submodules/TelegramUI/Sources/DeclareEncodables.swift:40@release-7.3.1 |
| hash | ContactsSettings | verified | 0x78923a16 submodules/TelegramCore/Sources/AccountManager.swift:137@release-7.3.1 |
| hash | ContentPrivacySettings | verified | 0x4f741932 submodules/TelegramCore/Sources/AccountManager.swift:120@release-7.3.1 |
| hash | CountriesList | verified | 0xdc36871f submodules/TelegramCore/Sources/AccountManager.swift:169@release-7.3.1 |
| hash | Country | verified | 0x57195997 submodules/TelegramCore/Sources/AccountManager.swift:167@release-7.3.1 |
| hash | Country.CountryCode | verified | 0x0bf8aea9 submodules/TelegramCore/Sources/AccountManager.swift:168@release-7.3.1 |
| hash | ExperimentalSettings | verified | 0xe56e548d submodules/TelegramUI/Sources/DeclareEncodables.swift:35@release-7.3.1 |
| hash | ExperimentalUISettings | verified | 0xc25d12e7 submodules/TelegramUI/Sources/DeclareEncodables.swift:36@release-7.3.1 |
| hash | FeaturedStickerPackItem | verified | 0xe9a38336 submodules/TelegramCore/Sources/AccountManager.swift:87@release-7.3.1 |
| hash | GeneratedMediaStoreSettings | verified | 0x3881aa28 submodules/TelegramUI/Sources/DeclareEncodables.swift:27@release-7.3.1 |
| hash | GlobalNotificationSettings | verified | 0xb68fec9f submodules/TelegramCore/Sources/AccountManager.swift:70@release-7.3.1 |
| hash | InAppNotificationSettings | verified | 0x8a9da8ce Telegram/NotificationService/Sources/Sync.swift:15@release-7.3.1 |
| hash | InstantPagePresentationSettings | verified | 0x54737cda submodules/TelegramUI/Sources/DeclareEncodables.swift:43@release-7.3.1 |
| hash | InstantPageStoredDetailsState | verified | 0x6c32a810 submodules/TelegramUI/Sources/DeclareEncodables.swift:45@release-7.3.1 |
| hash | InstantPageStoredState | verified | 0xa2d4a69f submodules/TelegramUI/Sources/DeclareEncodables.swift:44@release-7.3.1 |
| hash | IntentsSettings | verified | 0xe6031b75 submodules/TelegramUI/Sources/DeclareEncodables.swift:57@release-7.3.1 |
| hash | JSON | verified | 0xa4fac696 submodules/TelegramCore/Sources/AccountManager.swift:132@release-7.3.1 |
| hash | LimitsConfiguration | verified | 0xf2d36891 submodules/TelegramCore/Sources/AccountManager.swift:100@release-7.3.1 |
| hash | LocalizationListState | verified | 0x7cfe5e78 submodules/TelegramCore/Sources/AccountManager.swift:96@release-7.3.1 |
| hash | LocalizationSettings | verified | 0x00b3dddd submodules/TelegramCore/Sources/AccountManager.swift:95@release-7.3.1 |
| hash | LoggedOutAccountAttribute | verified | 0x3c30363c submodules/TelegramCore/Sources/AccountManager.swift:77@release-7.3.1 |
| hash | LoggingSettings | verified | 0x2e9479df submodules/TelegramCore/Sources/AccountManager.swift:114@release-7.3.1 |
| hash | MediaAutoDownloadSettings | verified | 0x5b942386 submodules/TelegramUI/Sources/DeclareEncodables.swift:25@release-7.3.1 |
| hash | MediaInputSettings | verified | 0x3a251a46 submodules/TelegramUI/Sources/DeclareEncodables.swift:39@release-7.3.1 |
| hash | MediaPlaybackStoredState | verified | 0x1a781c63 submodules/TelegramUI/Sources/DeclareEncodables.swift:55@release-7.3.1 |
| hash | MusicPlaybackSettings | verified | 0xa3cdf9cc submodules/TelegramUI/Sources/DeclareEncodables.swift:37@release-7.3.1 |
| hash | NetworkSettings | verified | 0x06954eac submodules/TelegramCore/Sources/AccountManager.swift:98@release-7.3.1 |
| hash | PeersNearbyState | verified | 0xd7fa3d8a submodules/TelegramCore/Sources/AccountManager.swift:158@release-7.3.1 |
| hash | PresentationPasscodeSettings | verified | 0x9372f5d3 submodules/TelegramUI/Sources/DeclareEncodables.swift:24@release-7.3.1 |
| hash | PresentationThemeSettings | verified | 0xef240d3f submodules/TelegramUI/Sources/DeclareEncodables.swift:28@release-7.3.1 |
| hash | ProxySettings | verified | 0x763a4215 submodules/TelegramCore/Sources/AccountManager.swift:97@release-7.3.1 |
| hash | RecentHashtagItem | verified | 0xb82afa37 submodules/TelegramCore/Sources/AccountManager.swift:76@release-7.3.1 |
| hash | RecentMediaItem | verified | 0xb61a3695 submodules/TelegramCore/Sources/AccountManager.swift:74@release-7.3.1 |
| hash | RecentPeerItem | verified | 0x866a5bcb submodules/TelegramCore/Sources/AccountManager.swift:75@release-7.3.1 |
| hash | RecentSettingsSearchQueryItem | verified | 0xdd03cc64 submodules/TelegramUI/Sources/DeclareEncodables.swift:52@release-7.3.1 |
| hash | RecentWallpaperSearchQueryItem | verified | 0xec2d186b submodules/TelegramUI/Sources/DeclareEncodables.swift:51@release-7.3.1 |
| hash | RecentWebSearchQueryItem | verified | 0x3cf191e8 submodules/TelegramUI/Sources/DeclareEncodables.swift:50@release-7.3.1 |
| hash | RemoteStorageConfiguration | verified | 0xa40600b8 submodules/TelegramCore/Sources/AccountManager.swift:99@release-7.3.1 |
| hash | SavedStickerItem | verified | 0x2b93677c submodules/TelegramCore/Sources/AccountManager.swift:110@release-7.3.1 |
| hash | SearchBotsConfiguration | verified | 0x129fa944 submodules/TelegramCore/Sources/AccountManager.swift:133@release-7.3.1 |
| hash | SecretChatSettings | verified | 0x0d8e27a1 submodules/TelegramCore/Sources/AccountManager.swift:138@release-7.3.1 |
| hash | StickerSettings | verified | 0xe84f444b submodules/TelegramUI/Sources/DeclareEncodables.swift:42@release-7.3.1 |
| hash | SuggestedLocalizationEntry | verified | 0xca93b260 submodules/TelegramCore/Sources/AccountManager.swift:102@release-7.3.1 |
| hash | TelegramTheme | verified | 0x008b3204 submodules/TelegramCore/Sources/AccountManager.swift:125@release-7.3.1 |
| hash | TelegramWallpaper | verified | 0x6399e547 submodules/TelegramCore/Sources/AccountManager.swift:124@release-7.3.1 |
| hash | TemporaryTwoStepPasswordToken | verified | 0x08f64d6b submodules/TelegramCore/Sources/AccountManager.swift:107@release-7.3.1 |
| hash | ThemeSettings | verified | 0x3d313bc2 submodules/TelegramCore/Sources/AccountManager.swift:126@release-7.3.1 |
| hash | VoiceCallSettings | verified | 0x90da8051 submodules/TelegramUI/Sources/DeclareEncodables.swift:34@release-7.3.1 |
| hash | VoipConfiguration | verified | 0xdb9b8aab submodules/TelegramCore/Sources/AccountManager.swift:101@release-7.3.1 |
| hash | VoipDerivedState | verified | 0xde9812ca submodules/TelegramUI/Sources/DeclareEncodables.swift:53@release-7.3.1 |
| hash | WalletCollection | verified | 0xf3653c8b submodules/TelegramCore/Sources/AccountManager.swift:153@release-7.3.1 |
| hash | WatchPresetSettings | verified | 0x3d434e8f submodules/TelegramUI/Sources/DeclareEncodables.swift:48@release-7.3.1 |
| hash | WebBrowserSettings | verified | 0xf4865c21 submodules/TelegramUI/Sources/DeclareEncodables.swift:56@release-7.3.1 |
| hash | WebSearchSettings | verified | 0x72190d5f submodules/TelegramUI/Sources/DeclareEncodables.swift:49@release-7.3.1 |
| hash | WidgetSettings | verified | 0x953b4f1a submodules/TelegramUI/Sources/DeclareEncodables.swift:60@release-7.3.1 |
| key | TelegramUser i | verified | int64 submodules/SyncCore/Sources/TelegramUser.swift:120 |
| key | TelegramUser fn | verified | string submodules/SyncCore/Sources/TelegramUser.swift:134 |
| key | TelegramUser ln | verified | string submodules/SyncCore/Sources/TelegramUser.swift:135 |
| key | TelegramUser un | verified | string submodules/SyncCore/Sources/TelegramUser.swift:137 |
| key | TelegramUser p | verified | string submodules/SyncCore/Sources/TelegramUser.swift:138 |
| key | TelegramUser fl | verified | int32 submodules/SyncCore/Sources/TelegramUser.swift:150 |
| key | TelegramUser bi | verified | object submodules/SyncCore/Sources/TelegramUser.swift:142 |
| key | TelegramUser ah | verified | int64 submodules/SyncCore/Sources/TelegramUser.swift:122 |
| key | TelegramGroup i | verified | int64 submodules/SyncCore/Sources/TelegramGroup.swift:110 |
| key | TelegramGroup t | verified | string submodules/SyncCore/Sources/TelegramGroup.swift:111 |
| key | TelegramGroup pc | verified | int32 submodules/SyncCore/Sources/TelegramGroup.swift:113 |
| key | TelegramGroup m | verified | int32 submodules/SyncCore/Sources/TelegramGroup.swift:121 |
| key | TelegramGroup d | verified | int32 submodules/SyncCore/Sources/TelegramGroup.swift:131 |
| key | TelegramChannel i | verified | int64 submodules/SyncCore/Sources/TelegramChannel.swift:189 |
| key | TelegramChannel t | verified | string submodules/SyncCore/Sources/TelegramChannel.swift:201 |
| key | TelegramChannel un | verified | string submodules/SyncCore/Sources/TelegramChannel.swift:202 |
| key | TelegramChannel d | verified | int32 submodules/SyncCore/Sources/TelegramChannel.swift:204 |
| key | TelegramChannel ps | verified | int32 submodules/SyncCore/Sources/TelegramChannel.swift:206 |
| key | TelegramChannel fl | verified | int32 submodules/SyncCore/Sources/TelegramChannel.swift:208 |
| key | TelegramSecretChat i | verified | int64 submodules/SyncCore/Sources/TelegramSecretChat.swift:33 |
| key | TelegramSecretChat r | verified | int64 submodules/SyncCore/Sources/TelegramSecretChat.swift:34 |
| key | TelegramSecretChat d | verified | int32 submodules/SyncCore/Sources/TelegramSecretChat.swift:37 |
| key | TelegramSecretChat o | verified | int32 submodules/SyncCore/Sources/TelegramSecretChat.swift:38 |
| key | TelegramSecretChat s | verified | int32 submodules/SyncCore/Sources/TelegramSecretChat.swift:39 |
| key | TelegramSecretChat at | verified | int32 submodules/SyncCore/Sources/TelegramSecretChat.swift:41 |
| key | TelegramSecretChat h | verified | int64 submodules/SyncCore/Sources/TelegramSecretChat.swift:36 |
| key | TelegramMediaAction _rawValue | verified | int32 submodules/SyncCore/Sources/TelegramMediaAction.swift:53 |
| key | TelegramMediaAction i | verified | int64 submodules/SyncCore/Sources/TelegramMediaAction.swift:86 |
| key | TelegramMediaAction dr | verified | int32 submodules/SyncCore/Sources/TelegramMediaAction.swift:83 |
| key | TelegramMediaAction d | verified | int32 submodules/SyncCore/Sources/TelegramMediaAction.swift:86 |
| key | TelegramMediaAction vc | verified | int32 submodules/SyncCore/Sources/TelegramMediaAction.swift:86 |
| key | TelegramMediaFile mt | verified | string submodules/SyncCore/Sources/TelegramMediaFile.swift:339 |
| key | TelegramMediaFile s64 | verified | - absent |
| key | TelegramMediaFile s | verified | int32 submodules/SyncCore/Sources/TelegramMediaFile.swift:340 |
| key | TelegramMediaFile at | verified | objectarray submodules/SyncCore/Sources/TelegramMediaFile.swift:345 |
| key | TelegramMediaFileAttribute t | verified | int32 submodules/SyncCore/Sources/TelegramMediaFile.swift:138 |
| key | TelegramMediaFileAttribute fn | verified | string submodules/SyncCore/Sources/TelegramMediaFile.swift:141 |
| key | EditedMessageAttribute d | verified | int32 submodules/SyncCore/Sources/EditedMessageAttribute.swift:15 |
| key | EditedMessageAttribute h | verified | int32 submodules/SyncCore/Sources/EditedMessageAttribute.swift:16 |
| key | ReplyMessageAttribute i | verified | int64 submodules/SyncCore/Sources/ReplyMessageAttribute.swift:18 |
| key | ReplyMessageAttribute p | verified | int64 submodules/SyncCore/Sources/ReplyMessageAttribute.swift:19 |
| key | AutoremoveTimeoutMessageAttribute t | verified | int32 submodules/SyncCore/Sources/AutoremoveTimeoutMessageAttribute.swift:16 |
| key | AutoremoveTimeoutMessageAttribute c | verified | int32 submodules/SyncCore/Sources/AutoremoveTimeoutMessageAttribute.swift:17 |
| key | TelegramCommunity i | verified | - absent |
| key | TelegramCommunity ah | verified | - absent |
| key | TelegramCommunity aht | verified | - absent |
| key | TelegramCommunity t | verified | - absent |
| key | TelegramCommunity ph | verified | - absent |
| key | TelegramCommunity d | verified | - absent |
| key | TelegramCommunity ps | verified | - absent |
| key | TelegramCommunity fl | verified | - absent |
| key | TelegramCommunity cid | verified | - absent |
| key | TelegramCommunity ar | verified | - absent |
| key | TelegramCommunity dbr | verified | - absent |
| fact | table.compact.t0 | verified | rowid at submodules/Postbox/Sources/MetadataTable.swift:14 |
| fact | table.compact.t2 | verified | rowid at submodules/Postbox/Sources/PeerTable.swift:5 |
| fact | table.compact.t7 | verified | rowid at submodules/Postbox/Sources/MessageHistoryTable.swift:70 |
| fact | table.compact.t16 | verified | without-rowid at submodules/Postbox/Sources/ContactTable.swift:5 |
| fact | postbox.version | verified | 25 at submodules/Postbox/Sources/Postbox.swift:1129 |
| fact | entry.layout | verified | type,stable_id,stable_version,data_flags,globally_unique_id,global_tags,grouping_key,group_stable_id,local_tags,thread_id,flags,tags,forward,author,text,attributes,media,media_refs at submodules/Postbox/Sources/MessageHistoryTable.swift:2114 |

release-7.3.1: 0 failed checks.

## Pin release-9.4.1

Commit 5bb8089449f1dbd1558a6cf3501fe05f9d3cf6ae (tag `release-9.4.1`, annotated tag object 5ed66395761022c7b04220d32f547ca374e09d7d, peeled with `git ls-remote <repository> refs/tags/release-9.4.1 refs/tags/release-9.4.1^{}`).

Fetched files (path at this pin, SHA-256):

| file | path | sha256 |
|---|---|---|
| file | submodules/Postbox/Sources/Coding.swift | dfdee7239bcc46d68d4f3b2b1dd6cc537d091a314915b401d3efcaddb9aa95a1 |
| file | submodules/Postbox/Sources/ContactTable.swift | d4baf2d506f08422c6d75344a7f128522612f7a13445c0ac754de4db295fca06 |
| file | submodules/Postbox/Sources/Message.swift | ad57b996701afa603fcb50f8dcb83d9900aad5b5cc7005b3261ced6d8754d886 |
| file | submodules/Postbox/Sources/MessageHistoryTable.swift | 6ccd4f16c0bde21dd0c86e44d98080d3f09bd55c5a622ed7dd796645cbc6cb70 |
| file | submodules/Postbox/Sources/MetadataTable.swift | 16fd79841aaebcee59163217a92dec53611082e0e1c15736b670d7b53859be17 |
| file | submodules/Postbox/Sources/Peer.swift | f91153539616ef174caabd5cf1aae59a3316861136c833f5c12e637164a02070 |
| file | submodules/Postbox/Sources/PeerChatStateTable.swift | a9c25f7e5ccab7136466e24bb6940cd9206a3adab2e3f9eeffa7299cee5ae6f1 |
| file | submodules/Postbox/Sources/PeerOperationLogTable.swift | cd7ce9e08effe59bd29d2a213715d06aa69d8df1b42f04f7403c45d64314e88c |
| file | submodules/Postbox/Sources/PeerTable.swift | 8507f7c3842c5ebd0bf1a3e2a0a13f2ebca2f76bc4801431f0b303c886a26e07 |
| file | submodules/Postbox/Sources/Postbox.swift | 95acda7797c499c27284cb9a5c7d541eda77ebc09bf7ebda2734777961386986 |
| file | submodules/Postbox/Sources/PreferencesEntry.swift | 66f8d03c6f71407fc8f180e7f9dc083d679785118c32b4ece8cda35629ba0346 |
| file | submodules/Postbox/Sources/SqliteValueBox.swift | c4b5bf8597425b976051f5d50f31eced4e6a8da7ad9c4330bf61daaad4c55bb9 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxEncoder.swift | d1b20346e192def5fbc8361c560f89f0008d1e87ce95b8cbab95d078d4e26f96 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxKeyedEncodingContainer.swift | b1d36dd0b40304cde9e85c65f683c8b36d7970a05fa77de4ece555b6b737c055 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxSingleValueEncodingContainer.swift | 2563434f8f9487857f8f35130afcdbecb406c12414ccd4cf149dae1b78b13495 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxUnkeyedEncodingContainer.swift | 39da1775d0321b8765a8057573c920bb5a8960308c17870b6925d4736ea495b9 |
| file | submodules/Postbox/Sources/ValueBox.swift | 0ff60b79be46fa8cc30d9f6dd63e7aff9c6d6258b0efb06c3867ccd81f53e291 |
| file | submodules/Postbox/Sources/ValueBoxKey.swift | ca83a0e2c4020d0dc3b7c6329876fc50859035df597c189f6a24d0a4465c4d78 |
| file | submodules/TelegramCore/Sources/Account/AccountManager.swift | a4ac4743ce8a841d3259927ad9ba8eb997dc0da8cd8ddc40e426aaeaf5db7130 |
| file | submodules/TelegramCore/Sources/ApiUtils/StoreMessage_Telegram.swift | 843acd77c01f8e6a972f29c33f319e5b1dbc8d421a90dca73574d8525bf2ab3c |
| file | submodules/TelegramCore/Sources/PendingMessages/EnqueueMessage.swift | 2a6afc1cc2869dcb9d65427d6f44345f5bdb2275df39310847677e55b970f5cd |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_AuthorizedAccountState.swift | 3d4526be047554f568c92b2c9525e95c54f6c120665cbd6bb4cd26c20cc9cc51 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift | 9390ff01cb2757ed68177bd9e1fab4e4f1991f8965997a02526fdb6e6738971e |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_CloudFileMediaResource.swift | 0fb56b10a6ab2cbf76e97bc190197d1584493295e7677452ca51cf30addee1bd |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift | 7b143a0e0609a38b67feaba34a71f4e3f0216c585564bd22cc35b8e3d06cb380 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift | 74162bf7cf376f6246c2723c217586be963d05ebf2e8bd59d5079111537dba40 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift | a6624c9995e59e8f9241ba6172765ed60436e973063149a394b49c3c5388513a |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatIncomingDecryptedOperation.swift | 207c847d64ff9eeef2064f53852540b6bc7a203731fcad23a9431156153f3ea6 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatIncomingEncryptedOperation.swift | ab4a0aa2294d84c43b219d84d0340b41a9536454e4e9b8572ae2fadfe280a7a0 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatKeychain.swift | 8154e31d352dcc34dcdf47d2463812893864eccb8d0d667c1f91167f670c3f7d |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatOutgoingOperation.swift | 6da833b53daf7fa8b55c5f91c7ea33c7a4f32a3b5f9d9080e8f458ef908a2ef0 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatState.swift | 2483541af7a83368495bb007109aebeadf3e2cdba43926dc51d27296451af441 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretFileEncryptionKey.swift | 8ab436e6489a3768cd918ac5f22937941cdd8885ee09e908345aff9b2bb6b3a7 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift | 61584ad943e04a92862c2494925dee0692720894ad3dd6f5e191f0d419d4bf2b |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift | 0c74496a7f3c3449228ae4c370dda310a3c0cfd68401bed71f8ef788fd0cc234 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift | 12711d6b7e82a6a1697ee28b98c722d9c62e87a96a984d009fc9b9fbe20b2119 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift | 22b4335b1bac2a264ec93a0f3772ad8d2cbd50e943c0081acb8ddc1ebf51afbe |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaImage.swift | 609bc6bac826d27d6deadc561b649751fa68e2ad763eed25f14dc0e6019e17dc |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift | a404fef47f4a6409e4e90e84b7698314806d4fbd0e2f1cd6dae4e2224ae66a52 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift | cc0aa4f0f60322e68328fe7d45da5817ce091118d247c400c592e01aba86fd71 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_UnauthorizedAccountState.swift | 830bfeb7f952c93b1b84679a8493fd76d026aaac3e940a9b07efdb45f74991e8 |
| file | submodules/TelegramUI/Sources/DeclareEncodables.swift | 9c41c666045a5537780454b0abe37477ddc0aea7b9cf9a9272bf9d6e5fed2b4c |

| check | row | verdict | evidence |
|---|---|---|---|
| member | AudioTranscriptionMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:190 |
| member | AuthorSignatureMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:151 |
| member | AuthorizedAccountState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:79 |
| member | AutoclearTimeoutMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:131 |
| member | AutoremoveTimeoutMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:130 |
| member | BotInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:106 |
| member | CachedChannelData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:108 |
| member | CachedGroupData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:107 |
| member | CachedSecretChatData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:150 |
| member | CachedUserData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:105 |
| member | ChannelMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:148 |
| member | ChannelState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:90 |
| member | CloudChatClearHistoryOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:135 |
| member | CloudChatRemoveChatOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:132 |
| member | CloudChatRemoveMessagesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:129 |
| member | CloudDocumentMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:98 |
| member | CloudDocumentSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:168 |
| member | CloudFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:89 |
| member | CloudPeerPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:169 |
| member | CloudPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:167 |
| member | CloudStickerPackThumbnailMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:170 |
| member | ConsumableContentMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:137 |
| member | ConsumablePersonalMentionMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:153 |
| member | ConsumePersonalMessageAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:154 |
| member | ContentRequiresValidationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:171 |
| member | EditedMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:117 |
| member | EmbeddedMediaStickersMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:177 |
| member | EmojiKeywordCollectionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:164 |
| member | EmojiKeywordItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:165 |
| member | EmojiSearchQueryMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:186 |
| member | EmptyMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:122 |
| member | ForwardCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:101 |
| member | ForwardOptionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:188 |
| member | ForwardSourceInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:115 |
| member | HttpReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:120 |
| member | ICloudFileResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:21 |
| member | InlineBotMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:92 |
| member | LocalFileGifMediaResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:19 |
| member | LocalFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:110 |
| member | LocalFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:113 |
| member | LocalFileVideoMediaResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:18 |
| member | MediaSpoilerMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:194 |
| member | NonPremiumMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:191 |
| member | NotificationInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:102 |
| member | OutgoingChatContextResultMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:119 |
| member | OutgoingContentInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:136 |
| member | OutgoingMessageInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:114 |
| member | OutgoingScheduleInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:173 |
| member | PeerAccessRestrictionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:183 |
| member | PeerGroupMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:149 |
| member | PendingReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:97 |
| member | PhotoLibraryMediaResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:20 |
| member | PromoChatListItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:181 |
| member | ReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:96 |
| member | ReadReactionAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:155 |
| member | RegularChatState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:91 |
| member | ReplyMarkupMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:118 |
| member | ReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:94 |
| member | ReplyThreadMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:95 |
| member | RestrictedContentMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:175 |
| member | SecretChatIncomingDecryptedOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:126 |
| member | SecretChatIncomingEncryptedOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:125 |
| member | SecretChatOutgoingOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:127 |
| member | SecretChatState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:124 |
| member | SecretFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:128 |
| member | SecureFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:158 |
| member | SendAsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:189 |
| member | SendScheduledMessageImmediatelyAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:176 |
| member | SourceReferenceMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:116 |
| member | StickerPackCollectionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:111 |
| member | StickerPackItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:112 |
| member | SynchronizeAppLogEventsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:161 |
| member | SynchronizeAutosaveItemOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:196 |
| member | SynchronizeChatInputStateOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:143 |
| member | SynchronizeChatListFiltersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:180 |
| member | SynchronizeConsumeMessageContentsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:134 |
| member | SynchronizeEmojiKeywordsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:166 |
| member | SynchronizeGroupedPeersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:156 |
| member | SynchronizeInstalledStickerPacksOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:141 |
| member | SynchronizeLocalizationUpdatesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:147 |
| member | SynchronizeMarkAllUnseenPersonalMessagesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:159 |
| member | SynchronizeMarkAllUnseenReactionsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:160 |
| member | SynchronizeMarkFeaturedStickerPacksAsSeenOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:142 |
| member | SynchronizePinnedChatsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:133 |
| member | SynchronizeRecentlyUsedMediaOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:146 |
| member | SynchronizeSavedGifsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:144 |
| member | SynchronizeSavedStickersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:145 |
| member | TelegramChannel | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:82 |
| member | TelegramDeviceContactImportedData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:157 |
| member | TelegramExtendedMedia | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:192 |
| member | TelegramGroup | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:81 |
| member | TelegramMediaAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:103 |
| member | TelegramMediaContact | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:85 |
| member | TelegramMediaDice | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:179 |
| member | TelegramMediaExpiredContent | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:152 |
| member | TelegramMediaFile | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:87 |
| member | TelegramMediaFile.VideoThumbnail | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:182 |
| member | TelegramMediaFileAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:88 |
| member | TelegramMediaGame | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:138 |
| member | TelegramMediaImage | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:83 |
| member | TelegramMediaImage.VideoRepresentation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:184 |
| member | TelegramMediaImageRepresentation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:84 |
| member | TelegramMediaInvoice | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:139 |
| member | TelegramMediaMap | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:86 |
| member | TelegramMediaPoll | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:162 |
| member | TelegramMediaUnsupported | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:163 |
| member | TelegramMediaWebFile | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:140 |
| member | TelegramMediaWebpage | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:99 |
| member | TelegramMediaWebpageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:178 |
| member | TelegramPeerNotificationSettings | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:104 |
| member | TelegramPeerUsername | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:193 |
| member | TelegramSecretChat | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:123 |
| member | TelegramUser | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:80 |
| member | TelegramUserPresence | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:109 |
| member | TextEntitiesMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:93 |
| member | TranslationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:195 |
| member | UnauthorizedAccountState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:78 |
| member | UpdateMessageReactionsAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:174 |
| member | ValidationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:185 |
| member | VideoLibraryMediaResource | verified | submodules/TelegramUI/Sources/DeclareEncodables.swift:17 |
| member | ViewCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:100 |
| member | WallpaperDataResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:187 |
| member | WasScheduledMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:172 |
| member | WebFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:121 |
| hash | WasScheduledMessageAttribute | verified | 0x3d99cd20 submodules/TelegramCore/Sources/Account/AccountManager.swift:172@release-9.4.1 |
| key | TelegramUser i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:186 |
| key | TelegramUser fn | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:200 |
| key | TelegramUser ln | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:201 |
| key | TelegramUser un | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:203 |
| key | TelegramUser p | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:204 |
| key | TelegramUser fl | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:216 |
| key | TelegramUser bi | verified | object submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:208 |
| key | TelegramUser ah | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:188 |
| key | TelegramGroup i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:117 |
| key | TelegramGroup t | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:118 |
| key | TelegramGroup pc | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:120 |
| key | TelegramGroup m | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:128 |
| key | TelegramGroup d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:138 |
| key | TelegramChannel i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:204 |
| key | TelegramChannel t | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:216 |
| key | TelegramChannel un | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:217 |
| key | TelegramChannel d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:219 |
| key | TelegramChannel ps | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:221 |
| key | TelegramChannel fl | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:223 |
| key | TelegramSecretChat i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:37 |
| key | TelegramSecretChat r | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:38 |
| key | TelegramSecretChat d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:41 |
| key | TelegramSecretChat o | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:42 |
| key | TelegramSecretChat s | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:43 |
| key | TelegramSecretChat at | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:45 |
| key | TelegramSecretChat h | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:40 |
| key | TelegramMediaAction _rawValue | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:106 |
| key | TelegramMediaAction i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:139 |
| key | TelegramMediaAction dr | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:136 |
| key | TelegramMediaAction d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:139 |
| key | TelegramMediaAction vc | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:139 |
| key | TelegramMediaFile mt | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:452 |
| key | TelegramMediaFile s64 | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:453 |
| key | TelegramMediaFile s | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:455 |
| key | TelegramMediaFile at | verified | objectarray submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:460 |
| key | TelegramMediaFileAttribute t | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:235 |
| key | TelegramMediaFileAttribute fn | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:238 |
| key | EditedMessageAttribute d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift:15 |
| key | EditedMessageAttribute h | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift:16 |
| key | ReplyMessageAttribute i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift:18 |
| key | ReplyMessageAttribute p | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift:19 |
| key | AutoremoveTimeoutMessageAttribute t | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift:24 |
| key | AutoremoveTimeoutMessageAttribute c | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift:25 |
| key | TelegramCommunity i | verified | - absent |
| key | TelegramCommunity ah | verified | - absent |
| key | TelegramCommunity aht | verified | - absent |
| key | TelegramCommunity t | verified | - absent |
| key | TelegramCommunity ph | verified | - absent |
| key | TelegramCommunity d | verified | - absent |
| key | TelegramCommunity ps | verified | - absent |
| key | TelegramCommunity fl | verified | - absent |
| key | TelegramCommunity cid | verified | - absent |
| key | TelegramCommunity ar | verified | - absent |
| key | TelegramCommunity dbr | verified | - absent |
| fact | table.compact.t0 | verified | rowid at submodules/Postbox/Sources/MetadataTable.swift:13 |
| fact | table.compact.t2 | verified | rowid at submodules/Postbox/Sources/PeerTable.swift:5 |
| fact | table.compact.t7 | verified | rowid at submodules/Postbox/Sources/MessageHistoryTable.swift:70 |
| fact | table.compact.t16 | verified | without-rowid at submodules/Postbox/Sources/ContactTable.swift:5 |
| fact | postbox.version | verified | 25 at submodules/Postbox/Sources/Postbox.swift:1325 |
| fact | entry.layout | verified | type,stable_id,stable_version,data_flags,globally_unique_id,global_tags,grouping_key,group_stable_id,local_tags,thread_id,flags,tags,forward,author,text,attributes,media,media_refs at submodules/Postbox/Sources/MessageHistoryTable.swift:2285 |

release-9.4.1: 0 failed checks.

## Pin release-11.5

Commit 8b6389e2a8a5aacba7971fc2fc7cace7fba937f2 (tag `release-11.5`, annotated tag object e1e8d8fdd34717d14173d5dc7619e570c5f47156, peeled with `git ls-remote <repository> refs/tags/release-11.5 refs/tags/release-11.5^{}`).

Fetched files (path at this pin, SHA-256):

| file | path | sha256 |
|---|---|---|
| file | submodules/Postbox/Sources/Coding.swift | 656fb39317986f103b3601d337fc40f1df738ca790c2b0a4ef945022529cf9b0 |
| file | submodules/Postbox/Sources/ContactTable.swift | d4baf2d506f08422c6d75344a7f128522612f7a13445c0ac754de4db295fca06 |
| file | submodules/Postbox/Sources/Message.swift | 4e3c1893b3b037e93e2a835ba24a0fc2b7c402cbc80c17ec459374790e624406 |
| file | submodules/Postbox/Sources/MessageHistoryTable.swift | 1ee93dd3d9baf6d0e278379d09315732eb3193ccbea9cf62e88de0a5dce78912 |
| file | submodules/Postbox/Sources/MetadataTable.swift | 16fd79841aaebcee59163217a92dec53611082e0e1c15736b670d7b53859be17 |
| file | submodules/Postbox/Sources/Peer.swift | f91153539616ef174caabd5cf1aae59a3316861136c833f5c12e637164a02070 |
| file | submodules/Postbox/Sources/PeerChatStateTable.swift | a9c25f7e5ccab7136466e24bb6940cd9206a3adab2e3f9eeffa7299cee5ae6f1 |
| file | submodules/Postbox/Sources/PeerOperationLogTable.swift | 70122e748ef0e5ac058c781ecb0f7825b82568f6757d946cab0ea47a78151341 |
| file | submodules/Postbox/Sources/PeerTable.swift | 8507f7c3842c5ebd0bf1a3e2a0a13f2ebca2f76bc4801431f0b303c886a26e07 |
| file | submodules/Postbox/Sources/Postbox.swift | 22329a35b4699c3497f5591297f061402d1ce182fef41224abb72b79ad35b9d7 |
| file | submodules/Postbox/Sources/PreferencesEntry.swift | 66f8d03c6f71407fc8f180e7f9dc083d679785118c32b4ece8cda35629ba0346 |
| file | submodules/Postbox/Sources/SqliteValueBox.swift | ad4810755d9e65f4b8656fb17e5a978f83c81c1a9769f3f324f43d7909961ff6 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxEncoder.swift | d1b20346e192def5fbc8361c560f89f0008d1e87ce95b8cbab95d078d4e26f96 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxKeyedEncodingContainer.swift | b1d36dd0b40304cde9e85c65f683c8b36d7970a05fa77de4ece555b6b737c055 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxSingleValueEncodingContainer.swift | 2563434f8f9487857f8f35130afcdbecb406c12414ccd4cf149dae1b78b13495 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxUnkeyedEncodingContainer.swift | b19adce7b225d90a6fadb19e4cd2cab8ad7d484f395e8942f9b51c3b185e2f16 |
| file | submodules/Postbox/Sources/ValueBox.swift | 0ff60b79be46fa8cc30d9f6dd63e7aff9c6d6258b0efb06c3867ccd81f53e291 |
| file | submodules/Postbox/Sources/ValueBoxKey.swift | fafd6c410065a4cca9893f64ec052a946d1e0c9145afaf5e126e90da74f4ace2 |
| file | submodules/TelegramCore/Sources/Account/AccountManager.swift | 67799133d94f3c323ea00bc969198d200d4375fdeacca55dc89b3fb2290c1cfd |
| file | submodules/TelegramCore/Sources/ApiUtils/StoreMessage_Telegram.swift | ae1c2b94ed33d491d3340d44f96ed39c0fd85d929612ae2ffde615db9af3055e |
| file | submodules/TelegramCore/Sources/PendingMessages/EnqueueMessage.swift | 3edb4bbdbebf6134262bf4d21ad54be73c2e2f5e0c2ce1cb6e5274dfdd42a87e |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_AuthorizedAccountState.swift | 3d4526be047554f568c92b2c9525e95c54f6c120665cbd6bb4cd26c20cc9cc51 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift | 47ba5da006259fa13f86e177a9f73d41e8e3f02465e448225431743367868218 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_CloudFileMediaResource.swift | 0fb56b10a6ab2cbf76e97bc190197d1584493295e7677452ca51cf30addee1bd |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift | 7b143a0e0609a38b67feaba34a71f4e3f0216c585564bd22cc35b8e3d06cb380 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift | 308f10ba39cebc1289ba97b1cb324a1ebe2a7b031aa91a14601f4ffcad49fc48 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift | 6bb8a7a45d9e86a280dce2832109ec1cd474050bf17daa5ca3a892303e6e86d1 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatIncomingDecryptedOperation.swift | 207c847d64ff9eeef2064f53852540b6bc7a203731fcad23a9431156153f3ea6 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatIncomingEncryptedOperation.swift | ab4a0aa2294d84c43b219d84d0340b41a9536454e4e9b8572ae2fadfe280a7a0 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatKeychain.swift | 8154e31d352dcc34dcdf47d2463812893864eccb8d0d667c1f91167f670c3f7d |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatOutgoingOperation.swift | 644b5fd139845c6a6b9c5f6ca99b142db954a0b9c93d051e73b81f8937ab1fae |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatState.swift | 2483541af7a83368495bb007109aebeadf3e2cdba43926dc51d27296451af441 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretFileEncryptionKey.swift | 8ab436e6489a3768cd918ac5f22937941cdd8885ee09e908345aff9b2bb6b3a7 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift | ae88da7cdb56be0b4ed3d1a3e138244d66505a9b66cfabcf69628398991021e0 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift | ba701edd04c47978f08731ffd0587ccb978252b2425832eb34e2a559b5033da0 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift | c9222504b3c75d2baa19aff4a2d9abe794e39f9e603d2905b56ab21b2c26b483 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift | 1838cd865f80efc7cef4cc6cccf035961a076c75e28fc0edb44a2736ad4a7ab6 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaImage.swift | 03e63b707bf98ac5b90b290962d5427ac21752bb08bdb4ba43d9141f765e5e2f |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift | 9ad358ec04f82472b28587ebdbbf1759da5ba75c343246329530d2d192037b36 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift | 62d91d91a5dcdb16484ec29a5a9e701e604387c132c3dd5fde0285f3dac275c6 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_UnauthorizedAccountState.swift | cbd5e9629b0ca0254f385d0197b91ba9ab45e1d186b31caec7003e6ec6b18f4c |
| file | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift | 3f12eef8c9decb46f289328bb4a6000f544304146a194c2ce8e22a4b3795bf40 |

| check | row | verdict | evidence |
|---|---|---|---|
| member | AudioTranscriptionMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:208 |
| member | AuthSessionInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:213 |
| member | AuthorSignatureMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:168 |
| member | AuthorizedAccountState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:90 |
| member | AutoclearTimeoutMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:148 |
| member | AutoremoveTimeoutMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:147 |
| member | BoostCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:117 |
| member | BotInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:122 |
| member | CachedChannelData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:124 |
| member | CachedGroupData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:123 |
| member | CachedSecretChatData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:167 |
| member | CachedUserData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:121 |
| member | ChannelMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:165 |
| member | ChannelState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:101 |
| member | CloudChatClearHistoryOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:152 |
| member | CloudChatRemoveChatOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:149 |
| member | CloudChatRemoveMessagesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:146 |
| member | CloudDocumentMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:113 |
| member | CloudDocumentSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:185 |
| member | CloudFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:100 |
| member | CloudPeerPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:186 |
| member | CloudPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:184 |
| member | CloudStickerPackThumbnailMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:187 |
| member | ConsumableContentMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:154 |
| member | ConsumablePersonalMentionMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:170 |
| member | ConsumePersonalMessageAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:171 |
| member | ContentRequiresValidationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:188 |
| member | DerivedDataMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:226 |
| member | EditedMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:134 |
| member | EffectMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:229 |
| member | EmbeddedMediaStickersMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:195 |
| member | EmojiKeywordCollectionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:181 |
| member | EmojiKeywordItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:182 |
| member | EmojiSearchQueryMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:204 |
| member | EmptyMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:139 |
| member | FactCheckMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:230 |
| member | ForwardCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:116 |
| member | ForwardOptionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:206 |
| member | ForwardSourceInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:131 |
| member | HttpReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:137 |
| member | ICloudFileResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:22 |
| member | InlineBotMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:103 |
| member | InlineBusinessBotMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:104 |
| member | InvertMediaMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:225 |
| member | LocalFileGifMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:20 |
| member | LocalFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:126 |
| member | LocalFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:129 |
| member | LocalFileVideoMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:19 |
| member | MapGeoAddress | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:221 |
| member | MapVenue | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:220 |
| member | MediaSpoilerMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:212 |
| member | NonPremiumMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:209 |
| member | NotificationInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:118 |
| member | OutgoingChatContextResultMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:136 |
| member | OutgoingContentInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:153 |
| member | OutgoingMessageInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:130 |
| member | OutgoingQuickReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:228 |
| member | OutgoingScheduleInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:190 |
| member | PeerAccessRestrictionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:201 |
| member | PeerGroupMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:166 |
| member | PendingProcessingMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:189 |
| member | PendingReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:111 |
| member | PendingStarsReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:112 |
| member | PhotoLibraryMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:21 |
| member | PromoChatListItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:199 |
| member | QuotedReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:107 |
| member | ReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:110 |
| member | ReadReactionAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:172 |
| member | RegularChatState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:102 |
| member | ReplyMarkupMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:135 |
| member | ReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:106 |
| member | ReplyStoryAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:108 |
| member | ReplyThreadMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:109 |
| member | RestrictedContentMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:193 |
| member | SecretChatIncomingDecryptedOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:143 |
| member | SecretChatIncomingEncryptedOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:142 |
| member | SecretChatOutgoingOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:144 |
| member | SecretChatState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:141 |
| member | SecretFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:145 |
| member | SecureFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:175 |
| member | SendAsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:207 |
| member | SendScheduledMessageImmediatelyAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:194 |
| member | SendStarsReactionsAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:192 |
| member | SourceAuthorInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:133 |
| member | SourceReferenceMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:132 |
| member | StickerPackCollectionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:127 |
| member | StickerPackItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:128 |
| member | SynchronizeAppLogEventsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:178 |
| member | SynchronizeAutosaveItemOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:216 |
| member | SynchronizeChatInputStateOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:160 |
| member | SynchronizeChatListFiltersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:198 |
| member | SynchronizeConsumeMessageContentsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:151 |
| member | SynchronizeEmojiKeywordsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:183 |
| member | SynchronizeGroupedPeersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:173 |
| member | SynchronizeInstalledStickerPacksOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:158 |
| member | SynchronizeLocalizationUpdatesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:164 |
| member | SynchronizeMarkAllUnseenPersonalMessagesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:176 |
| member | SynchronizeMarkAllUnseenReactionsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:177 |
| member | SynchronizeMarkFeaturedStickerPacksAsSeenOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:159 |
| member | SynchronizePeerStoriesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:219 |
| member | SynchronizePinnedChatsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:150 |
| member | SynchronizeRecentlyUsedMediaOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:163 |
| member | SynchronizeSavedGifsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:161 |
| member | SynchronizeSavedStickersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:162 |
| member | SynchronizeViewStoriesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:218 |
| member | TelegramApplicationIcons | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:227 |
| member | TelegramChannel | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:93 |
| member | TelegramDeviceContactImportedData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:174 |
| member | TelegramExtendedMedia | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:210 |
| member | TelegramGroup | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:92 |
| member | TelegramMediaAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:119 |
| member | TelegramMediaContact | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:96 |
| member | TelegramMediaDice | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:197 |
| member | TelegramMediaExpiredContent | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:169 |
| member | TelegramMediaFile | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:98 |
| member | TelegramMediaFile.VideoThumbnail | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:200 |
| member | TelegramMediaFileAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:99 |
| member | TelegramMediaGame | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:155 |
| member | TelegramMediaGiveaway | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:222 |
| member | TelegramMediaGiveawayResults | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:223 |
| member | TelegramMediaImage | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:94 |
| member | TelegramMediaImage.VideoRepresentation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:202 |
| member | TelegramMediaImageRepresentation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:95 |
| member | TelegramMediaInvoice | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:156 |
| member | TelegramMediaMap | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:97 |
| member | TelegramMediaPaidContent | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:231 |
| member | TelegramMediaPoll | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:179 |
| member | TelegramMediaStory | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:217 |
| member | TelegramMediaUnsupported | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:180 |
| member | TelegramMediaWebFile | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:157 |
| member | TelegramMediaWebpage | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:114 |
| member | TelegramMediaWebpageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:196 |
| member | TelegramPeerNotificationSettings | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:120 |
| member | TelegramPeerUsername | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:211 |
| member | TelegramSecretChat | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:140 |
| member | TelegramUser | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:91 |
| member | TelegramUserPresence | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:125 |
| member | TextEntitiesMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:105 |
| member | TranslationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:214 |
| member | TranslationMessageAttribute.Additional | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:215 |
| member | UnauthorizedAccountState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:89 |
| member | UpdateMessageReactionsAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:191 |
| member | ValidationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:203 |
| member | VideoLibraryMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:18 |
| member | ViewCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:115 |
| member | WallpaperDataResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:205 |
| member | WebFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:138 |
| member | WebpagePreviewMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:224 |
| key | TelegramUser i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:234 |
| key | TelegramUser fn | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:248 |
| key | TelegramUser ln | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:249 |
| key | TelegramUser un | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:251 |
| key | TelegramUser p | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:252 |
| key | TelegramUser fl | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:264 |
| key | TelegramUser bi | verified | object submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:256 |
| key | TelegramUser ah | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:236 |
| key | TelegramGroup i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:117 |
| key | TelegramGroup t | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:118 |
| key | TelegramGroup pc | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:120 |
| key | TelegramGroup m | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:128 |
| key | TelegramGroup d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:138 |
| key | TelegramChannel i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:272 |
| key | TelegramChannel t | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:284 |
| key | TelegramChannel un | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:285 |
| key | TelegramChannel d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:287 |
| key | TelegramChannel ps | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:289 |
| key | TelegramChannel fl | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:291 |
| key | TelegramSecretChat i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:37 |
| key | TelegramSecretChat r | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:38 |
| key | TelegramSecretChat d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:41 |
| key | TelegramSecretChat o | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:42 |
| key | TelegramSecretChat s | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:43 |
| key | TelegramSecretChat at | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:45 |
| key | TelegramSecretChat h | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:40 |
| key | TelegramMediaAction _rawValue | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:136 |
| key | TelegramMediaAction i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:169 |
| key | TelegramMediaAction dr | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:166 |
| key | TelegramMediaAction d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:169 |
| key | TelegramMediaAction vc | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:169 |
| key | TelegramMediaFile mt | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:488 |
| key | TelegramMediaFile s64 | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:489 |
| key | TelegramMediaFile s | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:491 |
| key | TelegramMediaFile at | verified | objectarray submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:496 |
| key | TelegramMediaFileAttribute t | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:247 |
| key | TelegramMediaFileAttribute fn | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:250 |
| key | EditedMessageAttribute d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift:15 |
| key | EditedMessageAttribute h | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift:16 |
| key | ReplyMessageAttribute i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift:23 |
| key | ReplyMessageAttribute p | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift:24 |
| key | AutoremoveTimeoutMessageAttribute t | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift:26 |
| key | AutoremoveTimeoutMessageAttribute c | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift:27 |
| key | TelegramCommunity i | verified | - absent |
| key | TelegramCommunity ah | verified | - absent |
| key | TelegramCommunity aht | verified | - absent |
| key | TelegramCommunity t | verified | - absent |
| key | TelegramCommunity ph | verified | - absent |
| key | TelegramCommunity d | verified | - absent |
| key | TelegramCommunity ps | verified | - absent |
| key | TelegramCommunity fl | verified | - absent |
| key | TelegramCommunity cid | verified | - absent |
| key | TelegramCommunity ar | verified | - absent |
| key | TelegramCommunity dbr | verified | - absent |
| fact | table.compact.t0 | verified | rowid at submodules/Postbox/Sources/MetadataTable.swift:13 |
| fact | table.compact.t2 | verified | rowid at submodules/Postbox/Sources/PeerTable.swift:5 |
| fact | table.compact.t7 | verified | rowid at submodules/Postbox/Sources/MessageHistoryTable.swift:70 |
| fact | table.compact.t16 | verified | without-rowid at submodules/Postbox/Sources/ContactTable.swift:5 |
| fact | postbox.version | verified | 25 at submodules/Postbox/Sources/Postbox.swift:1485 |
| fact | entry.layout | verified | type,stable_id,stable_version,data_flags,globally_unique_id,global_tags,grouping_key,group_stable_id,local_tags,thread_id,flags,tags,forward,author,text,attributes,media,media_refs,custom_tags at submodules/Postbox/Sources/MessageHistoryTable.swift:2411 |

release-11.5: 0 failed checks.

## Pin release-12.6

Commit b3d4c97da45b8932dbbfdde498138bf6fb152f27 (tag `release-12.6`, annotated tag object 7655dacf738061b9187406fdb01d6da76c9131c7, peeled with `git ls-remote <repository> refs/tags/release-12.6 refs/tags/release-12.6^{}`).

Fetched files (path at this pin, SHA-256):

| file | path | sha256 |
|---|---|---|
| file | submodules/Postbox/Sources/Coding.swift | 656fb39317986f103b3601d337fc40f1df738ca790c2b0a4ef945022529cf9b0 |
| file | submodules/Postbox/Sources/ContactTable.swift | d4baf2d506f08422c6d75344a7f128522612f7a13445c0ac754de4db295fca06 |
| file | submodules/Postbox/Sources/Message.swift | a110bf320f30b568238a205041479b96b807d478b626144e5a0f8c8de7d97ab5 |
| file | submodules/Postbox/Sources/MessageHistoryTable.swift | f40db2b78db3ec7865751b5e1a4d3efc92ae26d0125ec5a98086553a98bb2a09 |
| file | submodules/Postbox/Sources/MetadataTable.swift | 16fd79841aaebcee59163217a92dec53611082e0e1c15736b670d7b53859be17 |
| file | submodules/Postbox/Sources/Peer.swift | 5720ea1d91e57c76743399033cb5957c68a2e0a11e855c8e1732b122bab1e46a |
| file | submodules/Postbox/Sources/PeerChatStateTable.swift | a9c25f7e5ccab7136466e24bb6940cd9206a3adab2e3f9eeffa7299cee5ae6f1 |
| file | submodules/Postbox/Sources/PeerOperationLogTable.swift | 70122e748ef0e5ac058c781ecb0f7825b82568f6757d946cab0ea47a78151341 |
| file | submodules/Postbox/Sources/PeerTable.swift | 8507f7c3842c5ebd0bf1a3e2a0a13f2ebca2f76bc4801431f0b303c886a26e07 |
| file | submodules/Postbox/Sources/Postbox.swift | 3a5b54c0f77827ab82031306f02f6a41aaf89721e7bf82897aa13265d8a8b3b6 |
| file | submodules/Postbox/Sources/PreferencesEntry.swift | 66f8d03c6f71407fc8f180e7f9dc083d679785118c32b4ece8cda35629ba0346 |
| file | submodules/Postbox/Sources/SqliteValueBox.swift | da27e9d22d53e27a5b4be59c6e0ca0ee5fa8d5bf59ee64eaf5d2ac2877612816 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxEncoder.swift | d1b20346e192def5fbc8361c560f89f0008d1e87ce95b8cbab95d078d4e26f96 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxKeyedEncodingContainer.swift | b1d36dd0b40304cde9e85c65f683c8b36d7970a05fa77de4ece555b6b737c055 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxSingleValueEncodingContainer.swift | 2563434f8f9487857f8f35130afcdbecb406c12414ccd4cf149dae1b78b13495 |
| file | submodules/Postbox/Sources/Utils/Encoder/AdaptedPostboxUnkeyedEncodingContainer.swift | b19adce7b225d90a6fadb19e4cd2cab8ad7d484f395e8942f9b51c3b185e2f16 |
| file | submodules/Postbox/Sources/ValueBox.swift | 42ad37bcbd8d85d94991eaae0eab40dcc8e7c027fbc0cf84887d1294842e7a11 |
| file | submodules/Postbox/Sources/ValueBoxKey.swift | fafd6c410065a4cca9893f64ec052a946d1e0c9145afaf5e126e90da74f4ace2 |
| file | submodules/TelegramCore/Sources/Account/AccountManager.swift | ed2d1afd196caa799dd9cd4f3360bc0de566c4587357c4c1367e5992cd439baf |
| file | submodules/TelegramCore/Sources/ApiUtils/StoreMessage_Telegram.swift | ca8500eaf679eab75903d2cf7c9818ac7464292c1ca546b776c176a01dc4fa7f |
| file | submodules/TelegramCore/Sources/PendingMessages/EnqueueMessage.swift | ecf81e70338976390a025dde84c473612444e3f898910167039da80ef8217104 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_AuthorizedAccountState.swift | 3d4526be047554f568c92b2c9525e95c54f6c120665cbd6bb4cd26c20cc9cc51 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift | 47ba5da006259fa13f86e177a9f73d41e8e3f02465e448225431743367868218 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_CloudFileMediaResource.swift | eb9cad1e024f0250331174c1d38aeab06dae252b0116baf37f2c29eaf688d2f1 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift | 7b143a0e0609a38b67feaba34a71f4e3f0216c585564bd22cc35b8e3d06cb380 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_Namespaces.swift | 22d522ff0200918bb587255c468e91c94d0e91ea97c1dd6d6a90f7e83ed52785 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift | 41c739f09dad0166270f4ed90ec0c8f62db1f543c59a2ac2d65caa43b2d52843 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatIncomingDecryptedOperation.swift | 207c847d64ff9eeef2064f53852540b6bc7a203731fcad23a9431156153f3ea6 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatIncomingEncryptedOperation.swift | ab4a0aa2294d84c43b219d84d0340b41a9536454e4e9b8572ae2fadfe280a7a0 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatKeychain.swift | 8154e31d352dcc34dcdf47d2463812893864eccb8d0d667c1f91167f670c3f7d |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatOutgoingOperation.swift | 644b5fd139845c6a6b9c5f6ca99b142db954a0b9c93d051e73b81f8937ab1fae |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretChatState.swift | 2483541af7a83368495bb007109aebeadf3e2cdba43926dc51d27296451af441 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_SecretFileEncryptionKey.swift | 8ab436e6489a3768cd918ac5f22937941cdd8885ee09e908345aff9b2bb6b3a7 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift | 21185c4865dfedd3033589d40adc7d44ceea5beb6126ce52cf1331c5b3fa0a4a |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift | d61b451a275fb4df07a2c15feeebb7dcee1fdff2ee6be66b3bffca20ea95731e |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift | 536b9d029e314ea32a4911dac8b113adc6891b4b0ff6da549af8b0ece909b677 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift | c2e27ff692719eb2ccba70ad22f3cc184ae89254654b42e8caa5753414b34404 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaImage.swift | a75658be7bc4a93908dfb95a3521ee01afdb40cf165d153c33e1332e6d818355 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift | ec4200d27cb789f1c35dcf9c159c8a54872e3320553c9fc7ea3b70a195191c91 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift | b6b5ad518e98aa62976ea4c0c75cd1786c82b22ff51ee58f5af7e520c0be1da1 |
| file | submodules/TelegramCore/Sources/SyncCore/SyncCore_UnauthorizedAccountState.swift | 1c876980d994095378ec23e5347e80044e6cbbaa78fa2dc53a91134df7b6645e |
| file | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift | 6872eb9633e1489e88f2b0c304f05485a7e25b617b92852b30d241ab26826513 |

| check | row | verdict | evidence |
|---|---|---|---|
| member | AudioTranscriptionMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:211 |
| member | AuthSessionInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:216 |
| member | AuthorSignatureMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:169 |
| member | AuthorizedAccountState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:90 |
| member | AutoclearTimeoutMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:149 |
| member | AutoremoveTimeoutMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:148 |
| member | BoostCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:117 |
| member | BotInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:123 |
| member | CachedChannelData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:125 |
| member | CachedGroupData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:124 |
| member | CachedSecretChatData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:168 |
| member | CachedUserData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:122 |
| member | ChannelMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:166 |
| member | ChannelState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:101 |
| member | CloudChatClearHistoryOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:153 |
| member | CloudChatRemoveChatOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:150 |
| member | CloudChatRemoveMessagesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:147 |
| member | CloudDocumentMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:113 |
| member | CloudDocumentSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:186 |
| member | CloudFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:100 |
| member | CloudPeerPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:187 |
| member | CloudPhotoSizeMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:185 |
| member | CloudStickerPackThumbnailMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:188 |
| member | ConsumableContentMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:155 |
| member | ConsumablePersonalMentionMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:171 |
| member | ConsumePersonalMessageAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:172 |
| member | ContentRequiresValidationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:189 |
| member | DerivedDataMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:229 |
| member | EditedMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:135 |
| member | EffectMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:232 |
| member | EmbeddedMediaStickersMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:197 |
| member | EmojiKeywordCollectionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:182 |
| member | EmojiKeywordItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:183 |
| member | EmojiSearchQueryMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:206 |
| member | EmptyMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:140 |
| member | FactCheckMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:233 |
| member | ForwardCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:116 |
| member | ForwardOptionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:208 |
| member | ForwardSourceInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:132 |
| member | ForwardVideoTimestampAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:210 |
| member | HttpReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:138 |
| member | ICloudFileResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:23 |
| member | InlineBotMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:103 |
| member | InlineBusinessBotMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:104 |
| member | InvertMediaMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:228 |
| member | LocalFileAudioMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:20 |
| member | LocalFileGifMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:21 |
| member | LocalFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:127 |
| member | LocalFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:130 |
| member | LocalFileVideoMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:19 |
| member | MapGeoAddress | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:224 |
| member | MapVenue | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:223 |
| member | MediaSpoilerMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:215 |
| member | NonPremiumMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:212 |
| member | NotificationInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:119 |
| member | OutgoingChatContextResultMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:137 |
| member | OutgoingContentInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:154 |
| member | OutgoingMessageInfoAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:131 |
| member | OutgoingQuickReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:231 |
| member | OutgoingScheduleInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:191 |
| member | PaidStarsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:236 |
| member | ParticipantRankMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:118 |
| member | PeerAccessRestrictionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:203 |
| member | PeerGroupMessageStateVersionAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:167 |
| member | PendingProcessingMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:190 |
| member | PendingReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:111 |
| member | PendingStarsReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:112 |
| member | PhotoLibraryMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:22 |
| member | PostponeSendPaidMessageAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:194 |
| member | PromoChatListItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:201 |
| member | PublishedSuggestedPostMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:241 |
| member | QuotedReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:107 |
| member | ReactionsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:110 |
| member | ReadReactionAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:173 |
| member | RegularChatState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:102 |
| member | ReplyMarkupMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:136 |
| member | ReplyMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:106 |
| member | ReplyStoryAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:108 |
| member | ReplyThreadMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:109 |
| member | ReportDeliveryMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:235 |
| member | RestrictedContentMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:195 |
| member | ScheduledRepeatAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:243 |
| member | SecretChatIncomingDecryptedOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:144 |
| member | SecretChatIncomingEncryptedOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:143 |
| member | SecretChatOutgoingOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:145 |
| member | SecretChatState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:142 |
| member | SecretFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:146 |
| member | SecureFileMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:176 |
| member | SendAsMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:209 |
| member | SendScheduledMessageImmediatelyAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:196 |
| member | SendStarsReactionsAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:193 |
| member | SourceAuthorInfoMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:134 |
| member | SourceReferenceMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:133 |
| member | StickerPackCollectionInfo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:128 |
| member | StickerPackItem | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:129 |
| member | SuggestedPostMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:240 |
| member | SummarizationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:244 |
| member | SynchronizeAppLogEventsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:179 |
| member | SynchronizeAutosaveItemOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:219 |
| member | SynchronizeChatInputStateOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:161 |
| member | SynchronizeChatListFiltersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:200 |
| member | SynchronizeConsumeMessageContentsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:152 |
| member | SynchronizeEmojiKeywordsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:184 |
| member | SynchronizeGroupedPeersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:174 |
| member | SynchronizeInstalledStickerPacksOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:159 |
| member | SynchronizeLocalizationUpdatesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:165 |
| member | SynchronizeMarkAllUnseenPersonalMessagesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:177 |
| member | SynchronizeMarkAllUnseenReactionsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:178 |
| member | SynchronizeMarkFeaturedStickerPacksAsSeenOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:160 |
| member | SynchronizePeerStoriesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:222 |
| member | SynchronizePinnedChatsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:151 |
| member | SynchronizeRecentlyUsedMediaOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:164 |
| member | SynchronizeSavedGifsOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:162 |
| member | SynchronizeSavedStickersOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:163 |
| member | SynchronizeViewStoriesOperation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:221 |
| member | TelegramApplicationIcons | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:230 |
| member | TelegramChannel | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:93 |
| member | TelegramDeviceContactImportedData | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:175 |
| member | TelegramExtendedMedia | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:213 |
| member | TelegramGroup | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:92 |
| member | TelegramMediaAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:120 |
| member | TelegramMediaContact | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:96 |
| member | TelegramMediaDice | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:199 |
| member | TelegramMediaExpiredContent | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:170 |
| member | TelegramMediaFile | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:98 |
| member | TelegramMediaFile.VideoThumbnail | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:202 |
| member | TelegramMediaFileAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:99 |
| member | TelegramMediaGame | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:156 |
| member | TelegramMediaGiveaway | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:225 |
| member | TelegramMediaGiveawayResults | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:226 |
| member | TelegramMediaImage | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:94 |
| member | TelegramMediaImage.VideoRepresentation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:204 |
| member | TelegramMediaImageRepresentation | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:95 |
| member | TelegramMediaInvoice | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:157 |
| member | TelegramMediaLiveStream | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:242 |
| member | TelegramMediaMap | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:97 |
| member | TelegramMediaPaidContent | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:234 |
| member | TelegramMediaPoll | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:180 |
| member | TelegramMediaStory | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:220 |
| member | TelegramMediaTodo | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:237 |
| member | TelegramMediaTodo.Completion | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:239 |
| member | TelegramMediaTodo.Item | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:238 |
| member | TelegramMediaUnsupported | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:181 |
| member | TelegramMediaWebFile | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:158 |
| member | TelegramMediaWebpage | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:114 |
| member | TelegramMediaWebpageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:198 |
| member | TelegramPeerNotificationSettings | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:121 |
| member | TelegramPeerUsername | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:214 |
| member | TelegramSecretChat | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:141 |
| member | TelegramUser | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:91 |
| member | TelegramUserPresence | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:126 |
| member | TextEntitiesMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:105 |
| member | TranslationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:217 |
| member | TranslationMessageAttribute.Additional | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:218 |
| member | UnauthorizedAccountState | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:89 |
| member | UpdateMessageReactionsAction | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:192 |
| member | ValidationMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:205 |
| member | VideoLibraryMediaResource | verified | submodules/TelegramUI/Components/TelegramUIDeclareEncodables/Sources/TelegramUIDeclareEncodables.swift:18 |
| member | ViewCountMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:115 |
| member | WallpaperDataResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:207 |
| member | WebFileReferenceMediaResource | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:139 |
| member | WebpagePreviewMessageAttribute | verified | submodules/TelegramCore/Sources/Account/AccountManager.swift:227 |
| key | TelegramUser i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:293 |
| key | TelegramUser fn | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:307 |
| key | TelegramUser ln | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:308 |
| key | TelegramUser un | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:310 |
| key | TelegramUser p | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:311 |
| key | TelegramUser fl | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:323 |
| key | TelegramUser bi | verified | object submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:315 |
| key | TelegramUser ah | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramUser.swift:295 |
| key | TelegramGroup i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:187 |
| key | TelegramGroup t | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:188 |
| key | TelegramGroup pc | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:190 |
| key | TelegramGroup m | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:198 |
| key | TelegramGroup d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramGroup.swift:208 |
| key | TelegramChannel i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:334 |
| key | TelegramChannel t | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:346 |
| key | TelegramChannel un | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:347 |
| key | TelegramChannel d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:349 |
| key | TelegramChannel ps | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:351 |
| key | TelegramChannel fl | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramChannel.swift:353 |
| key | TelegramSecretChat i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:42 |
| key | TelegramSecretChat r | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:43 |
| key | TelegramSecretChat d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:46 |
| key | TelegramSecretChat o | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:47 |
| key | TelegramSecretChat s | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:48 |
| key | TelegramSecretChat at | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:50 |
| key | TelegramSecretChat h | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramSecretChat.swift:45 |
| key | TelegramMediaAction _rawValue | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:312 |
| key | TelegramMediaAction i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:345 |
| key | TelegramMediaAction dr | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:342 |
| key | TelegramMediaAction d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:345 |
| key | TelegramMediaAction vc | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaAction.swift:345 |
| key | TelegramMediaFile mt | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:844 |
| key | TelegramMediaFile s64 | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:845 |
| key | TelegramMediaFile s | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:847 |
| key | TelegramMediaFile at | verified | objectarray submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:852 |
| key | TelegramMediaFileAttribute t | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:365 |
| key | TelegramMediaFileAttribute fn | verified | string submodules/TelegramCore/Sources/SyncCore/SyncCore_TelegramMediaFile.swift:368 |
| key | EditedMessageAttribute d | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift:15 |
| key | EditedMessageAttribute h | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_EditedMessageAttribute.swift:16 |
| key | ReplyMessageAttribute i | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift:25 |
| key | ReplyMessageAttribute p | verified | int64 submodules/TelegramCore/Sources/SyncCore/SyncCore_ReplyMessageAttribute.swift:26 |
| key | AutoremoveTimeoutMessageAttribute t | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift:26 |
| key | AutoremoveTimeoutMessageAttribute c | verified | int32 submodules/TelegramCore/Sources/SyncCore/SyncCore_AutoremoveTimeoutMessageAttribute.swift:27 |
| key | TelegramCommunity i | verified | - absent |
| key | TelegramCommunity ah | verified | - absent |
| key | TelegramCommunity aht | verified | - absent |
| key | TelegramCommunity t | verified | - absent |
| key | TelegramCommunity ph | verified | - absent |
| key | TelegramCommunity d | verified | - absent |
| key | TelegramCommunity ps | verified | - absent |
| key | TelegramCommunity fl | verified | - absent |
| key | TelegramCommunity cid | verified | - absent |
| key | TelegramCommunity ar | verified | - absent |
| key | TelegramCommunity dbr | verified | - absent |
| fact | table.compact.t0 | verified | rowid at submodules/Postbox/Sources/MetadataTable.swift:13 |
| fact | table.compact.t2 | verified | rowid at submodules/Postbox/Sources/PeerTable.swift:5 |
| fact | table.compact.t7 | verified | rowid at submodules/Postbox/Sources/MessageHistoryTable.swift:70 |
| fact | table.compact.t16 | verified | without-rowid at submodules/Postbox/Sources/ContactTable.swift:5 |
| fact | postbox.version | verified | 25 at submodules/Postbox/Sources/Postbox.swift:1506 |
| fact | entry.layout | verified | type,stable_id,stable_version,data_flags,globally_unique_id,global_tags,grouping_key,group_stable_id,local_tags,thread_id,flags,tags,forward,author,text,attributes,media,media_refs,custom_tags at submodules/Postbox/Sources/MessageHistoryTable.swift:2411 |

release-12.6: 0 failed checks.
