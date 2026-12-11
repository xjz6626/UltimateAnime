import { reactive } from 'vue';
import { FollowLocal, UnfollowLocal } from '../api.js';

// Cards and detail dialogs share ownership of each subject's mutation.
export const followBusy = reactive(new Set());
const revisions = new Map();
export const followRevision = id => revisions.get(id) || 0;

export async function toggleSubjectFollow(subject, followed, onSuccess) {
  const id = subject.id;
  if (followBusy.has(id)) return;
  const target = !followed;
  followBusy.add(id);
  try {
    const result = await (target ? FollowLocal(subject) : UnfollowLocal(id));
    if (result !== 'Success' && !(target && result === 'Already followed')) throw new Error(result);
    revisions.set(id, followRevision(id) + 1);
    await onSuccess(target);
  } finally { followBusy.delete(id); }
}
