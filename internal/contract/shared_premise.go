package contract

// SharedPremiseParallel is the one sentence saying a mounted fact is not a
// lock: one fact may carry several intents, independent results on one machine
// may each be an intent, and the concurrency reading (/run's 409 and the board)
// decides when they run, not a per-fact or per-host rule. The executor brief
// (collaborationSection) and the commander round (commanderIdentityBase) both
// render it, and the collaborate and commander skills carry the same text
// verbatim; api.TestSharedPremiseSentenceIsTheSameInBriefRoundAndSkills holds
// all four places to it. It used to live only in the brief and the collaborate
// skill, and a commander that saw the mounting rule without it read
// `from_fact_ids` as the price of admission: it stopped registering when
// nothing ahead could be mounted.
const SharedPremiseParallel = "同一个前提可以同时挂多条意图并行：一条事实挂了几条意图、同一台机器上有几个互不依赖的结果，都可以各自登记并同时起跑；已有意图在跑不妨碍再登记再起跑，并发以 /run 的 409 和 board 的并发读数为准。"
