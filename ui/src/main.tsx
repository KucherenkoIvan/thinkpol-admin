import '@xyflow/react/dist/base.css'
import './main.css'
import { type Edge, type Node, type OnNodesChange, ReactFlow, useNodesState } from '@xyflow/react'
import { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { moveMachine, watchDrawing } from './api'

function Canvas() {
  const [nodes, setNodes, applyChanges] = useNodesState<Node>([])
  const [edges, setEdges] = useState<Edge[]>([])

  useEffect(
    () =>
      watchDrawing(({ machines, links }) => {
        setNodes((shown) =>
          machines.map(({ id, name, kind, x, y }) => {
            const before = shown.find((node) => node.id === id)
            // a machine in the owner's hand stays there
            const position = before?.dragging ? before.position : { x, y }
            return { ...before, id, position, className: kind, data: { label: name } }
          }),
        )
        setEdges(links.map(({ from, to }) => ({ id: `${from} ${to}`, source: from, target: to })))
      }),
    [setNodes],
  )

  // covers the end of a drag and the arrow keys
  const onNodesChange: OnNodesChange = (changes) => {
    applyChanges(changes)
    for (const { id, position, dragging } of changes.getByType('position')) {
      if (position && !dragging) void moveMachine(id, position)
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
    />
  )
}

createRoot(document.getElementById('root')!).render(<Canvas />)
