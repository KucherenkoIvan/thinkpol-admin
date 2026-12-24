import '@xyflow/react/dist/base.css'
import './main.css'
import { type Node, type OnNodesChange, Panel, ReactFlow, useNodesState } from '@xyflow/react'
import { useEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { isUnsaved, moveMachine, watchDrawing } from './api'
import type { Drawing } from './api.gen'

function Canvas() {
  const [nodes, setNodes, applyChanges] = useNodesState<Node>([])
  const [drawing, setDrawing] = useState<Drawing>({ machines: [], links: [] }) // as stored
  const [connected, setConnected] = useState(true)
  const [notSaved, setNotSaved] = useState(false)

  useEffect(() => watchDrawing(setDrawing, setConnected), [])

  useEffect(
    () =>
      setNodes((shown) =>
        drawing.machines.map(({ id, name, kind, x, y }) => {
          const before = shown.find((node) => node.id === id)
          // a machine in the owner's hand, or on its way to the server, stays there
          const position = before && (before.dragging || isUnsaved(id)) ? before.position : { x, y }
          return { ...before, id, position, className: kind, data: { label: name } }
        }),
      ),
    [drawing, setNodes],
  )
  const edges = useMemo(
    () => drawing.links.map(({ from, to }) => ({ id: `${from} ${to}`, source: from, target: to })),
    [drawing],
  )

  const onFailure = () => {
    setNotSaved(true)
    setDrawing((stored) => ({ ...stored })) // puts the machine back
  }

  // covers the end of a drag and the arrow keys
  const onNodesChange: OnNodesChange = (changes) => {
    applyChanges(changes)
    for (const { id, position, dragging } of changes.getByType('position')) {
      if (!position || dragging) continue
      setNotSaved(false)
      void moveMachine(id, position, onFailure)
    }
  }

  return (
    <ReactFlow
      nodes={nodes}
      edges={edges}
      onNodesChange={onNodesChange}
      nodesConnectable={false}
      deleteKeyCode={null}
      fitView
    >
      <Panel position="top-center" role="status">
        {!connected ? 'disconnected' : notSaved && 'not saved'}
      </Panel>
    </ReactFlow>
  )
}

createRoot(document.getElementById('root')!).render(<Canvas />)
