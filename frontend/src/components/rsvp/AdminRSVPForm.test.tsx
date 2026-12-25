import { beforeEach, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import AdminRSVPForm from './AdminRSVPForm';
import { api } from '../../services/api';
import type { GuestRSVP, PublicMember } from '../../types';
vi.mock('../../services/api', () => ({ api: { listMembers: vi.fn(), saveGuestRSVP: vi.fn(), deleteGuestRSVP: vi.fn(), adminAddRSVP: vi.fn() } }));
const payer: PublicMember = { id: 'payer', name: 'Pat Smith', nickname: '', profile_picture: '' };
const guest = { id: 'g1', guest_name: 'Alex', charged_to_user_id: 'payer', charged_to_user: payer, status: 'in' } as GuestRSVP;
const onSaved = vi.fn().mockResolvedValue(undefined);
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.deleteGuestRSVP).mockResolvedValue(undefined);
  vi.mocked(api.listMembers).mockResolvedValue([payer]);
  vi.mocked(api.saveGuestRSVP).mockResolvedValue(guest);
});
async function form(props: Partial<React.ComponentProps<typeof AdminRSVPForm>> = {}) {
  render(<AdminRSVPForm sessionId="s1" rsvps={[]} deadlinePassed={false} isFull={false} onSaved={onSaved} {...props} />);
  await screen.findByRole('option', { name: 'Pat' });
  return userEvent.setup();
}
it('adds an IN guest with a payer, then edits that record without changing the payer RSVP', async () => {
  const user = await form({ deadlinePassed: true });
  await user.selectOptions(screen.getByLabelText('Player type'), 'guest');
  expect(screen.getByLabelText('Response')).toHaveValue('in');
  expect(screen.queryByRole('option', { name: 'Maybe' })).not.toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Save guest RSVP' })).toBeDisabled();
  await user.type(screen.getByLabelText('Guest name'), ' Alex ');
  await user.selectOptions(screen.getByLabelText('Charged to member'), 'payer');
  await user.click(screen.getByRole('button', { name: 'Save guest RSVP' }));
  expect(api.saveGuestRSVP).toHaveBeenCalledWith('s1', { guest_name: 'Alex', charged_to_user_id: 'payer', status: 'in' }, undefined);
  expect(api.adminAddRSVP).not.toHaveBeenCalled();
  expect(await screen.findByRole('status')).toHaveTextContent("Alex's RSVP saved as In.");
  await user.selectOptions(screen.getByLabelText('Response'), 'out');
  await user.click(screen.getByRole('button', { name: 'Save guest RSVP' }));
  expect(api.saveGuestRSVP).toHaveBeenLastCalledWith('s1', { guest_name: 'Alex', charged_to_user_id: 'payer', status: 'out' }, 'g1');
});
it('allows editing a confirmed guest at capacity and setting them OUT', async () => {
  const user = await form({ guests: [guest], isFull: true });
  await user.selectOptions(screen.getByLabelText('Player type'), 'guest');
  await user.selectOptions(screen.getByLabelText('Guest RSVP'), 'g1');
  expect(screen.getByLabelText('Guest name')).toHaveValue('Alex');
  expect(screen.getByLabelText('Charged to member')).toHaveValue('payer');
  expect(screen.getByRole('button', { name: 'Save guest RSVP' })).toBeEnabled();
  await user.selectOptions(screen.getByLabelText('Response'), 'out');
  await user.click(screen.getByRole('button', { name: 'Save guest RSVP' }));
  expect(api.saveGuestRSVP).toHaveBeenCalledWith('s1', { guest_name: 'Alex', charged_to_user_id: 'payer', status: 'out' }, 'g1');
});
it('blocks a new IN guest when full but permits OUT', async () => {
  const user = await form({ isFull: true });
  await user.selectOptions(screen.getByLabelText('Player type'), 'guest');
  await user.type(screen.getByLabelText('Guest name'), 'Alex');
  await user.selectOptions(screen.getByLabelText('Charged to member'), 'payer');
  expect(screen.getByRole('button', { name: 'Save guest RSVP' })).toBeDisabled();
  await user.selectOptions(screen.getByLabelText('Response'), 'out');
  expect(screen.getByRole('button', { name: 'Save guest RSVP' })).toBeEnabled();
});
it('reports a failed save', async () => {
  vi.mocked(api.saveGuestRSVP).mockRejectedValue(new Error('offline'));
  const user = await form({ guests: [guest] });
  await user.selectOptions(screen.getByLabelText('Player type'), 'guest');
  await user.selectOptions(screen.getByLabelText('Guest RSVP'), 'g1');
  await user.click(screen.getByRole('button', { name: 'Save guest RSVP' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('Could not save this RSVP');
  expect(onSaved).not.toHaveBeenCalled();
});
it('does not offer guests after the session starts', async () => {
  await form({ allowGuests: false });
  expect(screen.queryByLabelText('Player type')).not.toBeInTheDocument();
});
it('opens a guest edit with saved details and changes only the paying member', async () => {
  const replacement = { ...payer, id: 'replacement', name: 'Krishna Smith' };
  vi.mocked(api.listMembers).mockResolvedValue([payer, replacement]);
  const cancel = vi.fn();
  const user = await form({ guests: [guest], initialGuest: guest, onCancelEdit: cancel, isFull: true });
  expect(screen.queryByLabelText('Player type')).not.toBeInTheDocument();
  expect(screen.queryByLabelText('Guest RSVP')).not.toBeInTheDocument();
  expect(screen.getByLabelText('Guest name')).toHaveValue('Alex');
  expect(screen.getByLabelText('Charged to member')).toHaveValue('payer');
  expect(screen.getByLabelText('Response')).toHaveValue('in');
  await user.selectOptions(screen.getByLabelText('Charged to member'), 'replacement');
  await user.click(screen.getByRole('button', { name: 'Save guest RSVP' }));
  expect(api.saveGuestRSVP).toHaveBeenCalledWith('s1', { guest_name: 'Alex', charged_to_user_id: 'replacement', status: 'in' }, 'g1');
  await user.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(cancel).toHaveBeenCalledOnce();
});
it('blocks a duplicate name and offers to edit the saved guest', async () => {
  const user = await form({ guests: [guest] });
  await user.selectOptions(screen.getByLabelText('Player type'), 'guest');
  await user.type(screen.getByLabelText('Guest name'), '  ALEX  ');
  await user.selectOptions(screen.getByLabelText('Charged to member'), 'payer');
  expect(screen.getByRole('alert')).toHaveTextContent('Alex already has an RSVP');
  expect(screen.getByRole('button', { name: 'Save guest RSVP' })).toBeDisabled();
  expect(api.saveGuestRSVP).not.toHaveBeenCalled();
  await user.click(screen.getByRole('button', { name: 'Edit existing guest' }));
  expect(screen.getByLabelText('Guest name')).toHaveValue('Alex');
  expect(screen.getByLabelText('Charged to member')).toHaveValue('payer');
  await user.selectOptions(screen.getByLabelText('Response'), 'out');
  await user.click(screen.getByRole('button', { name: 'Save guest RSVP' }));
  expect(api.saveGuestRSVP).toHaveBeenCalledWith('s1', { guest_name: 'Alex', charged_to_user_id: 'payer', status: 'out' }, 'g1');
});

it('removes the saved guest with one click without requiring valid form details', async () => {
  const user = await form({ guests: [guest], initialGuest: guest });
  await user.clear(screen.getByLabelText('Guest name'));
  await user.click(screen.getByRole('button', { name: 'Remove guest' }));
  expect(api.deleteGuestRSVP).toHaveBeenCalledWith('s1', 'g1');
  expect(api.deleteGuestRSVP).toHaveBeenCalledOnce();
  expect(onSaved).toHaveBeenCalledOnce();
  expect(api.saveGuestRSVP).not.toHaveBeenCalled();
});
it('retains a guest and shows the error when removal fails', async () => {
  vi.mocked(api.deleteGuestRSVP).mockRejectedValue(new Error('offline'));
  const user = await form({ guests: [{ ...guest, status: 'out' }], initialGuest: { ...guest, status: 'out' } });
  await user.click(screen.getByRole('button', { name: 'Remove guest' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('Could not remove this guest RSVP');
  expect(onSaved).not.toHaveBeenCalled();
  expect(screen.getByLabelText('Guest name')).toHaveValue('Alex');
  expect(screen.getByLabelText('Response')).toHaveValue('out');
});
it('clears a selected guest when another editor removes that RSVP', async () => {
  const props = { sessionId: 's1', rsvps: [], deadlinePassed: false, isFull: false, onSaved };
  const { rerender } = render(<AdminRSVPForm {...props} guests={[guest]} />);
  await screen.findByRole('option', { name: 'Pat' });
  const user = userEvent.setup();
  await user.selectOptions(screen.getByLabelText('Player type'), 'guest');
  await user.selectOptions(screen.getByLabelText('Guest RSVP'), 'g1');
  rerender(<AdminRSVPForm {...props} guests={[]} />);
  expect(screen.getByLabelText('Guest name')).toHaveValue('');
  expect(screen.getByLabelText('Charged to member')).toHaveValue('');
  expect(screen.queryByRole('button', { name: 'Remove guest' })).not.toBeInTheDocument();
});

it('uses updated guest details after another editor saves, while retaining edits to unchanged fields', async () => {
  const replacement = { ...payer, id: 'replacement', name: 'Krishna Smith' };
  vi.mocked(api.listMembers).mockResolvedValue([payer, replacement]);
  const props = { sessionId: 's1', rsvps: [], deadlinePassed: false, isFull: false, onSaved };
  const { rerender } = render(<AdminRSVPForm {...props} guests={[guest]} />);
  await screen.findByRole('option', { name: 'Pat' });
  const user = userEvent.setup();
  await user.selectOptions(screen.getByLabelText('Player type'), 'guest');
  await user.selectOptions(screen.getByLabelText('Guest RSVP'), 'g1');
  await user.selectOptions(screen.getByLabelText('Response'), 'out');

  // An unrelated refresh must not discard an unsaved response.
  rerender(<AdminRSVPForm {...props} guests={[{ ...guest }]} />);
  expect(screen.getByLabelText('Response')).toHaveValue('out');

  const updated = { ...guest, guest_name: 'Alex Guest', charged_to_user_id: replacement.id, charged_to_user: replacement };
  rerender(<AdminRSVPForm {...props} guests={[updated]} />);
  expect(screen.getByLabelText('Guest name')).toHaveValue('Alex Guest');
  expect(screen.getByLabelText('Charged to member')).toHaveValue(replacement.id);
  expect(screen.getByLabelText('Response')).toHaveValue('out');
  await user.click(screen.getByRole('button', { name: 'Save guest RSVP' }));
  expect(api.saveGuestRSVP).toHaveBeenCalledWith('s1', {
    guest_name: 'Alex Guest', charged_to_user_id: replacement.id, status: 'out',
  }, guest.id);
});

it('uses the saved response when another editor changes the guest status', async () => {
  const props = { sessionId: 's1', rsvps: [], deadlinePassed: false, isFull: false, onSaved };
  const { rerender } = render(<AdminRSVPForm {...props} guests={[guest]} />);
  await screen.findByRole('option', { name: 'Pat' });
  const user = userEvent.setup();
  await user.selectOptions(screen.getByLabelText('Player type'), 'guest');
  await user.selectOptions(screen.getByLabelText('Guest RSVP'), 'g1');
  rerender(<AdminRSVPForm {...props} guests={[{ ...guest, status: 'out' }]} />);
  expect(screen.getByLabelText('Response')).toHaveValue('out');
});
