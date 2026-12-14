package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
)

func (p *adapter) runnerNativeInput(content any, boundary bool) error {
	if p.turn.runner == nil {
		return nil
	}
	a := p.app
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.writeSQLLocked(p.turn.ctx, func(st *sqliteSessionTx) error {
		rows, err := st.tx.QueryContext(st.ctx, `SELECT id,body FROM runner_inputs WHERE execution_id=? AND state='claimed'`, p.turn.runner.ExecutionID)
		if err != nil {
			return err
		}
		ids := []string{}
		for rows.Next() {
			var id string
			var body []byte
			if err := rows.Scan(&id, &body); err != nil {
				rows.Close()
				return err
			}
			var input runnerInput
			if err := json.Unmarshal(body, &input); err != nil {
				rows.Close()
				return err
			}
			if input.TurnID == p.turn.runner.TurnID {
				ids = append(ids, id)
			}
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if !boundary && len(ids) > 0 {
			ids, err = runnerNativeInputMatches(content, ids)
			if err != nil {
				return err
			}
		}
		for _, id := range ids {
			if err := st.runnerInputState(id, "included"); err != nil {
				return err
			}
		}
		if len(ids) > 0 {
			execution, err := st.runnerExecution(p.turn.runner.ExecutionID)
			if err != nil {
				return err
			}
			return st.runnerEvent(execution, "input_included", map[string]any{"input_ids": ids, "turn_id": p.turn.runner.TurnID})
		}
		return nil
	})
}

// Native user content can be a projected source range rather than a resident
// string. Match the same exact input markers without materializing the message.
func runnerNativeInputMatches(content any, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	r, err := nativeTextReader(content)
	if err != nil {
		return nil, err
	}
	markers := make([][]byte, len(ids))
	matched := make([]bool, len(ids))
	longest := 0
	for i, id := range ids {
		markers[i] = []byte("Input " + id + " (")
		longest = max(longest, len(markers[i]))
	}
	buffer := make([]byte, protocolChunkSize+longest)
	carry := 0
	for {
		n, err := r.Read(buffer[carry:])
		size := carry + n
		for i, marker := range markers {
			matched[i] = matched[i] || bytes.Contains(buffer[:size], marker)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		carry = min(longest-1, size)
		copy(buffer, buffer[size-carry:size])
	}
	result := []string{}
	for i, id := range ids {
		if matched[i] {
			result = append(result, id)
		}
	}
	return result, nil
}

func (st *sqliteSessionTx) runnerSteeringState(inputID, state, turnID string) error {
	var body []byte
	err := st.tx.QueryRowContext(st.ctx, `SELECT body FROM runner_inputs WHERE id=?`, inputID).Scan(&body)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var input runnerInput
	if err := json.Unmarshal(body, &input); err != nil {
		return err
	}
	input.State, input.TurnID = state, turnID
	body, err = runnerJSON(input)
	if err != nil {
		return err
	}
	_, err = st.tx.ExecContext(st.ctx, `UPDATE runner_inputs SET state=?,body=? WHERE id=?`, state, body, inputID)
	return err
}
