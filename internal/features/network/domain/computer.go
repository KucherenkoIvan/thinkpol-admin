package domain

// CheckSpaceName refuses a name that the overlay's names can't have.
func CheckSpaceName(name string) error {
	if !nodeName.MatchString(name) {
		return Refuse("a name is lowercase letters, digits and dashes")
	}
	return nil
}

// CheckComputer refuses what a computer that people sit at doesn't do. It is asked before
// thinkpol makes keys.
func (s SpaceSnapshot) CheckComputer(on Switches) error {
	if s.Broken != "" {
		return Refuse(s.Broken)
	}
	if on.ToAllow() != (Switches{}) {
		return Refuse("this computer takes LAN and Tunnel only")
	}
	if on == (Switches{}) {
		return Refuse("switch one on")
	}
	return nil
}

// AddComputer puts this computer into the draft as the node that its keys make it. In the
// draft already it stays as it is.
func AddComputer(id NodeID, name string, on Switches) Action {
	return func(s *Space) error {
		s.state.Computer = id
		s.changed()
		if s.state.Draft.Node(id) != nil {
			return nil
		}
		if s.Live().Node(id) != nil { // it would come back as it is there
			return Refuse("it is in the last map: take back that it goes")
		}
		return s.Edit(edit(func(n *Network) {
			n.Nodes = append(n.Nodes, Node{ID: id, Name: name, Switches: on, Icon: "laptop"})
		}))
	}
}

// NameForComputer is one that no node has.
func (s *Space) NameForComputer(except ...string) string { return s.freeName("laptop", except...) }
