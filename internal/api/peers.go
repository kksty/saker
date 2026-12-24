package api

import (
	"encoding/json"
	"net/http"

	"github.com/kksty/saker/internal/project"
)

type peerPolicyResponse struct {
	PeerPolicy project.PeerPolicy `json:"peer_policy"`
	Mode       string             `json:"mode"`
}

func (s *Server) peerPolicyResponse() peerPolicyResponse {
	pol := project.PeerPolicy{Mode: project.PeerPolicyOpen}
	if s.Project != nil {
		pol = s.Project.PeerPolicyView()
	}
	return peerPolicyResponse{PeerPolicy: pol, Mode: pol.Mode}
}

func (s *Server) getPeerPolicy(w http.ResponseWriter, r *http.Request) {
	if s.Project == nil {
		writeErr(w, http.StatusServiceUnavailable, "项目未初始化：协作接口不可用")
		return
	}
	writeJSON(w, http.StatusOK, s.peerPolicyResponse())
}

func (s *Server) updatePeerPolicy(w http.ResponseWriter, r *http.Request) {
	if s.Project == nil {
		writeErr(w, http.StatusServiceUnavailable, "项目未初始化：协作接口不可用")
		return
	}
	var req project.PeerPolicy
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是 JSON")
		return
	}
	pol, err := s.Project.SetPeerPolicy(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, peerPolicyResponse{PeerPolicy: pol, Mode: pol.Mode})
}

func (s *Server) peerAllowed(from, to string) bool {
	if s.Project == nil {
		return true
	}
	return s.Project.PeerAllowed(from, to)
}
