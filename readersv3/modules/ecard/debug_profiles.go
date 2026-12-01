package ecard

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"wisemed-labreaders/readersv3/shared/apibridge"
)

// Only explicit test profile fields are stored: never PIN, challenge or SDK token.
type debugPatient struct {
	CNP        string `json:"cnp"`
	CID        string `json:"cid"`
	CardNumber string `json:"card_number"`
	LastName   string `json:"last_name"`
	FirstName  string `json:"first_name"`
}
type debugProfile struct {
	ID              string        `json:"id"`
	Kind            string        `json:"kind"`
	Contract        *Contract     `json:"contract,omitempty"`
	Patient         *debugPatient `json:"patient,omitempty"`
	Source          string        `json:"source"`
	EnrollmentFiles []string      `json:"enrollment_files,omitempty"`
	Updated         int64         `json:"updated"`
}

func profileID(value interface{}) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (s *store) saveDebugProfile(owner string, p debugProfile) (debugProfile, error) {
	if p.Kind == "contract" && p.Contract != nil && p.Patient == nil {
		if err := p.Contract.Validate(); err != nil {
			return p, err
		}
		p.ID = profileID(p.Contract)
	} else if p.Kind == "patient" && p.Patient != nil && p.Contract == nil {
		v := p.Patient
		v.CNP = strings.TrimSpace(v.CNP)
		v.CID = strings.TrimSpace(v.CID)
		if v.CID == "" && (v.CNP == "" || v.CNP == "0000000000000") {
			return p, errors.New("debug patient identity required")
		}
		for _, value := range []string{v.CNP, v.CID, v.CardNumber, v.LastName, v.FirstName} {
			if len(value) > 256 || strings.ContainsAny(value, "\r\n\x00") {
				return p, errors.New("invalid debug patient field")
			}
		}
		identity := "cid:" + v.CID
		if v.CID == "" {
			identity = "cnp:" + v.CNP
		}
		p.ID = profileID(identity)
	} else {
		return p, errors.New("invalid debug profile")
	}
	p.Updated = time.Now().UnixNano()
	// Serialize read/merge/write to preserve names when a later read contains only IDs.
	tx, err := s.db.Begin()
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	aad := "ecard-profile:" + owner + ":" + p.Kind + ":" + p.ID
	if p.Patient != nil || p.Contract != nil {
		var oldBlob []byte
		err = tx.QueryRow(`SELECT payload FROM debug_profiles WHERE owner=? AND kind=? AND id=?`, owner, p.Kind, p.ID).Scan(&oldBlob)
		if err != nil && err != sql.ErrNoRows {
			return p, err
		}
		if err == nil {
			var old debugProfile
			if err = s.open(oldBlob, aad, &old); err != nil {
				return p, err
			}
			if p.Contract != nil {
				seen := map[string]bool{}
				files := []string{}
				for _, name := range append(old.EnrollmentFiles, p.EnrollmentFiles...) {
					if !seen[name] {
						seen[name] = true
						files = append(files, name)
					}
				}
				p.EnrollmentFiles = files
			}
			if p.Patient != nil && old.Patient != nil {
				pairs := [][2]*string{{&p.Patient.CNP, &old.Patient.CNP}, {&p.Patient.CardNumber, &old.Patient.CardNumber}, {&p.Patient.LastName, &old.Patient.LastName}, {&p.Patient.FirstName, &old.Patient.FirstName}}
				for _, pair := range pairs {
					if *pair[0] == "" {
						*pair[0] = *pair[1]
					}
				}
			}
		}
	}
	blob, err := s.seal(p, aad)
	if err != nil {
		return p, err
	}
	_, err = tx.Exec(`INSERT INTO debug_profiles(owner,kind,id,updated,payload) VALUES(?,?,?,?,?) ON CONFLICT(owner,kind,id) DO UPDATE SET updated=excluded.updated,payload=excluded.payload`, owner, p.Kind, p.ID, p.Updated, blob)
	if err != nil {
		return p, err
	}
	return p, tx.Commit()
}
func (s *store) debugProfiles(owner string, all bool) ([]debugProfile, error) {
	query := `SELECT owner,kind,id,payload FROM debug_profiles`
	args := []interface{}{}
	if !all {
		query += ` WHERE owner=?`
		args = append(args, owner)
	}
	query += ` ORDER BY updated DESC`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []debugProfile{}
	seen := map[string]bool{}
	for rows.Next() {
		var own, kind, id string
		var blob []byte
		var p debugProfile
		if err = rows.Scan(&own, &kind, &id, &blob); err != nil {
			return nil, err
		}
		if err = s.open(blob, "ecard-profile:"+own+":"+kind+":"+id, &p); err != nil {
			return nil, err
		}
		// Local administrator sees API and local profiles once per identity.
		if !seen[kind+id] {
			out = append(out, p)
			seen[kind+id] = true
		}
	}
	return out, rows.Err()
}
func (m *Module) debugProfilesAPI(w http.ResponseWriter, r *http.Request, owner string, admin bool) {
	if !admin {
		fail(w, 403, errors.New("administrator required"))
		return
	}
	_, remote := apibridge.PrincipalFrom(r.Context())
	switch r.Method {
	case "GET":
		profiles, err := m.store.debugProfiles(owner, !remote)
		if err != nil {
			fail(w, 500, errors.New("debug profiles storage failed"))
			return
		}
		respond(w, 200, map[string]interface{}{"items": profiles})
	case "POST":
		var p debugProfile
		if err := decode(w, r, &p); err != nil {
			fail(w, 400, err)
			return
		}
		p.Source = "manual"
		saved, err := m.store.saveDebugProfile(owner, p)
		if err != nil {
			fail(w, 400, err)
			return
		}
		respond(w, 200, map[string]interface{}{"ok": true, "profile": saved})
	case "DELETE":
		var in struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		}
		if err := decode(w, r, &in); err != nil {
			fail(w, 400, err)
			return
		}
		if in.ID == "" || (in.Kind != "contract" && in.Kind != "patient") {
			fail(w, 400, errors.New("invalid debug profile"))
			return
		}
		query := `DELETE FROM debug_profiles WHERE id=? AND kind=?`
		args := []interface{}{in.ID, in.Kind}
		if remote {
			query += ` AND owner=?`
			args = append(args, owner)
		}
		if _, err := m.store.db.Exec(query, args...); err != nil {
			fail(w, 500, errors.New("debug profiles storage failed"))
			return
		}
		respond(w, 200, map[string]bool{"ok": true})
	default:
		fail(w, 405, errors.New("use GET POST or DELETE for debug profiles"))
	}
}

// Save after ObtineToken succeeds, even if a later PIN/card step fails.
// A locally synthesized offline token is not a successful UM authentication.
func (m *Module) rememberTokenContract(owner string, contract Contract, event Reply) {
	if event.Event != "um_token_request_finished" {
		return
	}
	var result struct {
		Received bool   `json:"received"`
		Offline  *bool  `json:"offline"`
		Host     string `json:"enrollment_host"`
		Endpoint string `json:"enrollment_endpoint"`
	}
	if json.Unmarshal(event.Data, &result) != nil || !result.Received || result.Offline == nil || *result.Offline {
		return
	}
	profile := debugProfile{Kind: "contract", Contract: &contract, Source: "obtine_token"}
	if name, err := (TDXIdentity{Contract: contract, Host: result.Host, UMEndpoint: result.Endpoint}).filename(); err == nil {
		profile.EnrollmentFiles = []string{name}
	}
	if _, err := m.store.saveDebugProfile(owner, profile); err != nil {
		log.Print("ecard: debug contract profile could not be saved")
	}
}

// Read results have no secrets: project only the patient fields used for tests.
func (m *Module) rememberDebugPatient(owner string, req Request, answer Reply) {
	if !answer.OK || req.Operation != "read" {
		return
	}
	var fields map[string]interface{}
	if json.Unmarshal(answer.Data, &fields) != nil {
		return
	}
	str := func(key string) string { v, _ := fields[key].(string); return v }
	patient := debugPatient{CNP: str("B4"), CID: str("C1"), CardNumber: str("A1"), LastName: str("B1"), FirstName: str("B2")}
	if patient.CID == "" && (patient.CNP == "" || patient.CNP == "0000000000000") {
		return
	}
	if _, err := m.store.saveDebugProfile(owner, debugProfile{Kind: "patient", Patient: &patient, Source: "successful_read"}); err != nil {
		log.Print("ecard: debug patient profile could not be saved")
	}
}
