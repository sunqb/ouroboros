--------------------------- MODULE QueueScheduler ---------------------------
EXTENDS Naturals, FiniteSets

CONSTANTS Tasks, Partitions, MaxConcurrency, MaxPrio

VARIABLES
  state,
  part,
  itemType,
  prio,
  seq,
  nextSeq

vars == <<state, part, itemType, prio, seq, nextSeq>>

TaskStates == {"Idle", "Queued", "Active", "Done", "Canceled"}

ActiveTasks == {t \in Tasks : state[t] = "Active"}
ActiveCount == Cardinality(ActiveTasks)

PartitionIdle(p) ==
  \A t \in Tasks : (state[t] = "Active" /\ part[t] = p) => FALSE

HigherPriorityReady(t, u) ==
  /\ state[u] = "Queued"
  /\ PartitionIdle(part[u])
  /\ (prio[u] > prio[t] \/ (prio[u] = prio[t] /\ seq[u] < seq[t]))

Init ==
  /\ state = [t \in Tasks |-> "Idle"]
  /\ part \in [Tasks -> Partitions]
  /\ itemType \in [Tasks -> {"feature", "bugfix"}]
  /\ prio = [t \in Tasks |-> 0]
  /\ seq = [t \in Tasks |-> 0]
  /\ nextSeq = 1

Enqueue(t) ==
  /\ state[t] = "Idle"
  /\ nextSeq <= Cardinality(Tasks)
  /\ state' = [state EXCEPT ![t] = "Queued"]
  /\ prio' = [prio EXCEPT ![t] = IF itemType[t] = "bugfix" THEN 2 ELSE 1]
  /\ seq' = [seq EXCEPT ![t] = nextSeq]
  /\ nextSeq' = nextSeq + 1
  /\ UNCHANGED <<part, itemType>>

Dequeue(t) ==
  /\ state[t] = "Queued"
  /\ ActiveCount < MaxConcurrency
  /\ PartitionIdle(part[t])
  /\ ~(\E u \in Tasks : u /= t /\ HigherPriorityReady(t, u))
  /\ state' = [state EXCEPT ![t] = "Active"]
  /\ prio' = [prio EXCEPT ![t] = 0]
  /\ UNCHANGED <<part, itemType, seq, nextSeq>>

Promote(t) ==
  /\ state[t] = "Queued"
  /\ prio[t] < MaxPrio
  /\ prio' = [prio EXCEPT ![t] = MaxPrio]
  /\ UNCHANGED <<state, part, itemType, seq, nextSeq>>

CancelQueued(t) ==
  /\ state[t] = "Queued"
  /\ state' = [state EXCEPT ![t] = "Canceled"]
  /\ prio' = [prio EXCEPT ![t] = 0]
  /\ UNCHANGED <<part, itemType, seq, nextSeq>>

FinishActive(t) ==
  /\ state[t] = "Active"
  /\ state' = [state EXCEPT ![t] = "Done"]
  /\ UNCHANGED <<part, itemType, prio, seq, nextSeq>>

CancelActive(t) ==
  /\ state[t] = "Active"
  /\ state' = [state EXCEPT ![t] = "Canceled"]
  /\ UNCHANGED <<part, itemType, prio, seq, nextSeq>>

Restart ==
  /\ \E t \in Tasks : state[t] = "Queued"
  /\ UNCHANGED vars

StutterOnAllDone ==
  /\ \A t \in Tasks : state[t] \in {"Done", "Canceled"}
  /\ UNCHANGED vars

Next ==
  \/ \E t \in Tasks :
       \/ Enqueue(t)
       \/ Dequeue(t)
       \/ Promote(t)
       \/ CancelQueued(t)
       \/ FinishActive(t)
       \/ CancelActive(t)
  \/ Restart
  \/ StutterOnAllDone

Spec == Init /\ [][Next]_vars

TypeOK ==
  /\ state \in [Tasks -> TaskStates]
  /\ part \in [Tasks -> Partitions]
  /\ itemType \in [Tasks -> {"feature", "bugfix"}]
  /\ prio \in [Tasks -> 0..MaxPrio]
  /\ seq \in [Tasks -> 0..Cardinality(Tasks)]
  /\ nextSeq \in 1..(Cardinality(Tasks) + 1)

PartitionMutualExclusion ==
  \A p \in Partitions :
    Cardinality({t \in Tasks : state[t] = "Active" /\ part[t] = p}) <= 1

GlobalConcurrencyBound ==
  ActiveCount <= MaxConcurrency

ActiveSlotBound ==
  ActiveCount <= Cardinality(Partitions)

NonQueuedHasNoPriority ==
  \A t \in Tasks : state[t] /= "Queued" => prio[t] = 0

=============================================================================
