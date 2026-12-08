# 0012: taskmgr is not a knowledge base

The store holds documents and does not interpret them, rank them or feed them to anything.

Rejected: a retrieval layer, indexing, embedding, or the assembly of stored documents into the
context of an agent, because each needs an index kept current beside the store, and a store is plain
text files with no index and no daemon ([0001](0001-a-store-is-plain-text-files-with-no-database.md)).
