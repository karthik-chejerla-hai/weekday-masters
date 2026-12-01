import { render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import ParticipantRow from './ParticipantRow';

it('names the payer first while keeping the guest identifiable for removal', () => {
  const line = { user_id: 'u1', name: 'Priya', guest_name: 'Sam', in_base: true, in_extra: false, comped: false };
  render(<ParticipantRow line={line} costed={{ ...line, amount_cents: 3877 }} hasExtraHour={false}
    onChange={vi.fn()} onRemove={vi.fn()} />);
  expect(screen.getByRole('listitem')).toHaveTextContent('Priya (for guest Sam)');
  expect(screen.getByRole('listitem')).toHaveTextContent('$38.77');
  expect(screen.getByRole('button', { name: 'Remove Sam' })).toBeInTheDocument();
});
